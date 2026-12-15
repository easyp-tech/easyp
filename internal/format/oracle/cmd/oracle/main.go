// Command oracle prints what the protocompile oracle makes of .proto files:
// corrupt decision, errors and either the formatted output or the token
// spans. It is a debugging aid for easyp format; tests use package oracle.
//
//	go run ./cmd/oracle [-tokens] file.proto...
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/easyp-tech/easyp/internal/format/oracle"
)

func main() {
	tokens := flag.Bool("tokens", false, "print token spans")
	flag.Parse()
	for _, path := range flag.Args() {
		src, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		res, err := oracle.Parse(filepath.Base(path), src)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		fmt.Printf("== %s corrupt=%v errors=%d\n", path, res.Corrupt, len(res.Errors))
		for _, d := range res.Errors {
			fmt.Printf("%d:%d:%s\n", d.Line, d.Column, d.Message)
		}
		if *tokens {
			for _, t := range res.Tokens {
				fmt.Printf("[%d,%d) %q\n", t.Start, t.End, src[t.Start:t.End])
			}
		}
	}
}
