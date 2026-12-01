// qnxgap typechecks a program and all its dependencies for GOOS=qnx from
// source and reports every type error, grouped by package. Run it with the
// QNX-enabled go on PATH. The errors are the porting work list: missing
// syscall definitions, missing per-OS files and so on. It exits 1 when any
// package has errors, so it can serve as a build gate.
//
//	qnxgap DIR PATTERN
package main

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: qnxgap DIR PATTERN")
		os.Exit(2)
	}
	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedTypes | packages.NeedSyntax | packages.NeedDeps | packages.NeedImports | packages.NeedModule,
		Dir:  os.Args[1],
		Env:  append(os.Environ(), "GOOS=qnx", "GOARCH=arm64", "CGO_ENABLED=0", "GOFLAGS=-mod=mod"),
	}
	roots, err := packages.Load(cfg, os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if len(roots) == 0 {
		fmt.Fprintln(os.Stderr, "qnxgap: pattern matched no packages")
		os.Exit(1)
	}
	for _, r := range roots {
		if r.Name == "" && len(r.Errors) == 0 {
			fmt.Fprintf(os.Stderr, "qnxgap: %s did not load\n", r.PkgPath)
			os.Exit(1)
		}
	}
	byPkg := map[string][]string{}
	total := 0
	packages.Visit(roots, nil, func(p *packages.Package) {
		for _, e := range p.Errors {
			msg := e.Msg
			if i := strings.Index(msg, " (ignoring"); i > 0 {
				msg = msg[:i]
			}
			byPkg[p.PkgPath] = append(byPkg[p.PkgPath], msg)
			total++
		}
	})
	paths := make([]string, 0, len(byPkg))
	for p := range byPkg {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	fmt.Printf("%d packages with errors, %d errors\n", len(paths), total)
	for _, p := range paths {
		errs := byPkg[p]
		fmt.Printf("\n%s (%d)\n", p, len(errs))
		seen := map[string]bool{}
		for _, e := range errs {
			if !seen[e] {
				seen[e] = true
				fmt.Println("  ", e)
			}
		}
	}
	if total > 0 {
		os.Exit(1)
	}
}
