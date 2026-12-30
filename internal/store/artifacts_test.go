package store

import "testing"

func TestArtifactCachePaths(t *testing.T) {
	s := openTest(t)
	const payload1 = `{"merge_base_sha":"b1","head_sha":"h1"}`

	// Miss, then hit.
	if _, found, err := s.LookupArtifact("b1", "h1", "v1", "meta.v1"); err != nil {
		t.Fatalf("LookupArtifact miss: %v", err)
	} else if found {
		t.Fatal("unexpected cache hit before upsert")
	}
	if _, err := s.UpsertArtifact("b1", "h1", "v1", "meta.v1", payload1); err != nil {
		t.Fatalf("UpsertArtifact: %v", err)
	}
	a, found, err := s.LookupArtifact("b1", "h1", "v1", "meta.v1")
	if err != nil || !found {
		t.Fatalf("LookupArtifact hit: found=%v err=%v", found, err)
	}
	if a.Payload != payload1 {
		t.Errorf("payload = %q, want %q", a.Payload, payload1)
	}

	// Upsert replaces the payload but keeps one row (--force path).
	const payload2 = `{"merge_base_sha":"b1","head_sha":"h1","forced":true}`
	id2, err := s.UpsertArtifact("b1", "h1", "v1", "meta.v1", payload2)
	if err != nil {
		t.Fatalf("forced UpsertArtifact: %v", err)
	}
	if id2 != a.ID {
		t.Errorf("upsert changed artifact id: %d != %d", id2, a.ID)
	}
	a, _, _ = s.LookupArtifact("b1", "h1", "v1", "meta.v1")
	if a.Payload != payload2 || !a.UpdatedAt.Valid {
		t.Errorf("forced upsert: payload=%q updated=%v", a.Payload, a.UpdatedAt.Valid)
	}

	// Same SHAs, different extractor version: separate cache entry.
	if _, err := s.UpsertArtifact("b1", "h1", "v2", "meta.v1", payload2); err != nil {
		t.Fatalf("UpsertArtifact v2: %v", err)
	}
	if _, found, _ := s.LookupArtifact("b1", "h1", "v2", "meta.v1"); !found {
		t.Error("v2 artifact missing")
	}

	// Same SHAs and extractor version, different schema version: never a
	// cache hit across contract versions, even if the extractor forgot to
	// bump.
	if _, err := s.UpsertArtifact("b1", "h1", "v1", "meta.v2", payload2); err != nil {
		t.Fatalf("UpsertArtifact meta.v2: %v", err)
	}
	v2a, found, _ := s.LookupArtifact("b1", "h1", "v1", "meta.v2")
	if !found || v2a.ID == a.ID {
		t.Errorf("meta.v2 artifact: found=%v id=%d, want distinct row", found, v2a.ID)
	}

	// A run that misses the cache extracts and finalizes transactionally.
	runID, err := s.CreateRun("/repos/adju", "origin/HEAD", "HEAD")
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	artID, err := s.FinalizeRunWithArtifact(runID, "b1", "h1", "v1", "meta.v1", payload2)
	if err != nil {
		t.Fatalf("FinalizeRunWithArtifact: %v", err)
	}
	if artID != a.ID {
		t.Errorf("finalized artifact id %d, want existing %d", artID, a.ID)
	}
	r, err := s.GetRun(runID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if r.Status != StatusOK || r.CacheHit || r.ArtifactID.Int64 != artID {
		t.Errorf("finalized run: status=%q cache_hit=%v artifact=%v",
			r.Status, r.CacheHit, r.ArtifactID.Int64)
	}

	// A cache-hit run links to the existing artifact without extraction.
	runID2, _ := s.CreateRun("/repos/adju", "origin/HEAD", "HEAD")
	if err := s.FinalizeRunFromCache(runID2, artID, "v1"); err != nil {
		t.Fatalf("FinalizeRunFromCache: %v", err)
	}
	r2, _ := s.GetRun(runID2)
	if !r2.CacheHit || r2.ArtifactID.Int64 != artID {
		t.Errorf("cache-hit run: cache_hit=%v artifact=%v", r2.CacheHit, r2.ArtifactID.Int64)
	}
}
