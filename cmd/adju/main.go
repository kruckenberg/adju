package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	switch os.Args[1] {
	case "run":
		if err := runCmd(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "adju run: %v\n", err)
			os.Exit(1)
		}
	case "serve":
		if err := serveCmd(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "adju serve: %v\n", err)
			os.Exit(1)
		}
	case "upgrade":
		fmt.Println("upgrade: not implemented yet")
	case "-h", "--help", "help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

func runCmd(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	repo := fs.String("repo", ".", "path to git repository")
	base := fs.String("base", "main", "base git ref")
	head := fs.String("head", "HEAD", "head git ref")
	if err := fs.Parse(args); err != nil {
		return err
	}

	fmt.Printf("adju run: repo=%s base=%s head=%s (not implemented yet)\n", *repo, *base, *head)
	return nil
}

func serveCmd(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:0", "loopback listen address")
	if err := fs.Parse(args); err != nil {
		return err
	}

	fmt.Printf("adju serve: addr=%s (not implemented yet)\n", *addr)
	return nil
}

func usage() {
	fmt.Fprintf(os.Stderr, `adju — local-first review brief tool

Usage:
  adju <command> [flags]

Commands:
  run      Generate a review brief for a git diff
  serve    Start the loopback web UI and API server
  upgrade  Self-update the adju binary
`)
}
