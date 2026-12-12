package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBatchRejectsConflictsBeforeRequests(t *testing.T) {
	var calls atomic.Int32
	useTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(400)
	})
	for _, rows := range []string{
		"{\"prompt\":\"A\",\"out\":\"same.png\"}\n{\"prompt\":\"B\",\"out\":\"same.png\"}",
		"{\"prompt\":\"A\",\"quality\":\"low\"}\n{\"prompt\":\"A\",\"quality\":\"high\"}",
		"{\"prompt\":\"A\",\"out\":\"sub/a\",\"n\":2}\n{\"prompt\":\"B\",\"out\":\"sub/./a-2.png\"}",
	} {
		input := testFile(t, "in.jsonl", rows)
		for _, extra := range [][]string{nil, {"--dry-run"}, {"--force"}} {
			err := runBatch(append([]string{"--input", input, "--out-dir", t.TempDir()}, extra...))
			if err == nil || !strings.Contains(err.Error(), "duplicate output") || calls.Load() != 0 {
				t.Fatal("conflict was not rejected before requests", err, calls.Load())
			}
		}
	}
}

func TestBatchPaths(t *testing.T) {
	png := testPNG(t)
	useTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		item := map[string]string{"b64_json": base64.StdEncoding.EncodeToString(png)}
		json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{item, item}})
	})
	dir := t.TempDir()
	jobs := testFile(t, "jobs.jsonl", "{\"prompt\":\"test\",\"out\":\"sub/test\",\"n\":2}")
	if err := runBatch([]string{"--model", "fixed", "--input", jobs, "--out-dir", dir}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"test-1.png", "test-2.png"} {
		b, err := os.ReadFile(filepath.Join(dir, "sub", name))
		if err != nil || !bytes.Equal(b, png) {
			t.Fatal(name, err)
		}
	}
	args := commonArgs{outDir: dir, model: "fixed", quality: "auto", size: "auto", n: 1, maxAttempts: 1, timeout: time.Second}
	absolute := filepath.Join(t.TempDir(), "out.png")
	plans, err := planBatch([]batchJob{{Prompt: "one", Out: absolute}}, args)
	if err != nil || plans[0].paths[0] != absolute {
		t.Fatal("absolute output changed", err)
	}
	if _, err := planBatch([]batchJob{{Prompt: "two", Out: "../outside.png"}}, args); err == nil {
		t.Fatal("relative output escaped --out-dir")
	}
}

func TestBatchFailFast(t *testing.T) {
	var calls atomic.Int32
	useTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(400)
	})
	args := commonArgs{outDir: t.TempDir(), model: "fixed", quality: "auto", size: "auto", n: 1, maxAttempts: 1, timeout: time.Second}
	plans, err := planBatch([]batchJob{{Prompt: "a"}, {Prompt: "b"}, {Prompt: "c"}}, args)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		workers  int
		failFast bool
		want     int
	}{{1, true, 1}, {1, false, 3}, {2, false, 3}} {
		calls.Store(0)
		results := executeBatch(plans, tc.workers, tc.failFast)
		if int(calls.Load()) != tc.want || len(results) != 3 {
			t.Fatal(tc, calls.Load(), results)
		}
		for i, r := range results {
			if r.Index != i+1 || r.Skipped != (i >= tc.want) || r.OK || (r.Error == "") != r.Skipped {
				t.Fatal("wrong job status", r)
			}
		}
	}
}
