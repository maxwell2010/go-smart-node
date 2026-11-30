package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	bsc "mintcandy/bsc-core"
	"os"
	"time"
)

func main() {
	f, e := bsc.NewFixture(uint64(time.Now().UnixMilli()))
	if e != nil {
		fmt.Println(`{"error":"fixture init"}`)
		os.Exit(1)
	}
	b, _ := json.Marshal(struct {
		Kind  string
		State bsc.State
	}{"SYNTHETIC_CONSENSUS_NOT_LIVE_BSC", f.State})
	fmt.Println(string(b))
	scan := bufio.NewScanner(os.Stdin)
	scan.Buffer(make([]byte, 4096), 1048576)
	for scan.Scan() {
		var roots bsc.ExecutionRoots
		if json.Unmarshal(scan.Bytes(), &roots) != nil {
			fmt.Println(`{"error":"invalid root request"}`)
			continue
		}
		proof, e := f.Produce(roots, uint64(time.Now().UnixMilli()))
		if e != nil {
			fmt.Println(`{"error":"fixture generation failed"}`)
			continue
		}
		b, _ = json.Marshal(proof)
		fmt.Println(string(b))
	}
}
