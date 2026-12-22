package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/vedirat/einoprof"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] != "merge" {
		usage()
	}
	flags := flag.NewFlagSet("merge", flag.ExitOnError)
	file := flags.String("o", "report.html", "Output HTML filename inside the session directory")
	flags.Parse(os.Args[2:])
	if flags.NArg() != 1 {
		usage()
	}
	path, err := einoprof.Merge(einoprof.MergeConfig{Dir: flags.Arg(0), Filename: *file})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(path)
}
func usage() { fmt.Fprintln(os.Stderr, "Usage: einoprof merge [-o report.html] DIRECTORY"); os.Exit(2) }
