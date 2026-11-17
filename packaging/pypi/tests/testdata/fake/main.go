// Command fake stands in for the native tokenhound binary in the PyPI launcher tests
// (packaging/pypi/tests/test_main.py). It lives under testdata so `go build ./...`,
// vet and lint skip it; the tests build it with `go build -o <dir>/tokenhound[.exe]`.
//
// Commands (the first argument):
//
//	exit N    exit with code N
//	args ...  print the remaining arguments as JSON
//	scan -    copy stdin to stdout as "stdin:<data>", write "fake stderr" to stderr, exit 1
//	version   print "tokenhound fake"
//	pid       print this process id
//	whoami    print this executable's path
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
)

func main() {
	if len(os.Args) < 2 {
		os.Exit(99)
	}
	rest := os.Args[2:]
	switch os.Args[1] {
	case "exit":
		n, _ := strconv.Atoi(rest[0])
		os.Exit(n)
	case "args":
		if rest == nil {
			rest = []string{}
		}
		b, _ := json.Marshal(rest)
		fmt.Println(string(b))
	case "scan":
		data, _ := io.ReadAll(os.Stdin)
		fmt.Print("stdin:" + string(data))
		fmt.Fprintln(os.Stderr, "fake stderr")
		os.Exit(1)
	case "version":
		fmt.Println("tokenhound fake")
	case "pid":
		fmt.Println(os.Getpid())
	case "whoami":
		exe, _ := os.Executable()
		fmt.Println(exe)
	default:
		fmt.Fprintln(os.Stderr, "fake: unknown command "+os.Args[1])
		os.Exit(99)
	}
}
