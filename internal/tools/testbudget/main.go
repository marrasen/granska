// Command testbudget reads go test -json, prints the failures and the slowest tests, and fails on a test or a
// suite over its budget. BUDGET=4 multiplies the limits, for a slow machine.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
)

const (
	perTest = 0.5  // seconds
	total   = 10.0 // seconds, all tests together
)

type event struct {
	Action, Package, Test, ImportPath, Output string
	Elapsed                                   float64
}

func main() {
	times := 1.0
	if v, err := strconv.ParseFloat(os.Getenv("BUDGET"), 64); err == nil {
		times = v
	}
	out, took, bad := map[string][]string{}, map[string]float64{}, false
	sum, cached, pkgs := 0.0, 0, 0
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 64<<20)
	for in.Scan() {
		var e event
		if json.Unmarshal(in.Bytes(), &e) != nil {
			fmt.Println(in.Text())
			continue
		}
		key := e.Package + e.ImportPath + " " + e.Test
		switch e.Action {
		case "output", "build-output":
			out[key] = append(out[key], e.Output)
			if e.Test == "" && strings.Contains(e.Output, "(cached)") {
				cached++
			}
		case "fail", "build-fail":
			bad = true
			fmt.Printf("FAIL %s\n%s", key, strings.Join(out[key], ""))
		case "pass":
			if e.Test == "" {
				pkgs++
			} else if !strings.Contains(e.Test, "/") {
				took[key] = e.Elapsed
				sum += e.Elapsed
			}
		}
	}
	names := make([]string, 0, len(took))
	for k := range took {
		names = append(names, k)
	}
	sort.Slice(names, func(i, j int) bool { return took[names[i]] > took[names[j]] })
	for i, k := range names {
		if took[k] > perTest*times {
			bad = true
			fmt.Printf("OVER BUDGET %.2fs %s\n", took[k], k)
		} else if i < 3 && took[k] >= 0.1 {
			fmt.Printf("slowest %.2fs %s\n", took[k], k)
		}
	}
	if sum > total*times {
		bad = true
		fmt.Printf("OVER BUDGET: the tests take %.1fs together, over %.1fs\n", sum, total*times)
	}
	fmt.Printf("%d packages (%d cached), %d tests, %.1fs\n", pkgs, cached, len(names), sum)
	if bad {
		os.Exit(1)
	}
}
