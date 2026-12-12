package main

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

type plannedJob struct {
	prompt string
	paths  []string
	args   commonArgs
}

// Expand all variants before starting any paid work. Even --force only
// authorizes replacing existing files, never another job's output.
func planBatch(jobs []batchJob, defaults commonArgs) ([]plannedJob, error) {
	plans := make([]plannedJob, len(jobs))
	owners := make(map[string]int)
	for i, job := range jobs {
		args := defaults
		if job.Model != "" {
			args.model = job.Model
		}
		if job.Size != "" {
			args.size = job.Size
		}
		if job.Quality != "" {
			args.quality = job.Quality
		}
		if job.N != 0 {
			args.n = job.N
		}
		if err := validateCommon(args); err != nil {
			return nil, fmt.Errorf("job %d: %w", i+1, err)
		}
		prompt := strings.TrimSpace(job.Prompt)
		paths := outputPaths(job.Out, "", prompt, args.n)
		for j, path := range paths {
			if !filepath.IsAbs(path) {
				if !filepath.IsLocal(path) {
					return nil, fmt.Errorf("job %d: relative output must stay under --out-dir", i+1)
				}
				path = filepath.Join(args.outDir, path)
			}
			paths[j] = path
			key, err := filepath.Abs(path)
			if err != nil {
				return nil, fmt.Errorf("job %d: invalid output path: %w", i+1, err)
			}
			if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
				key = strings.ToLower(key)
			}
			if previous, found := owners[key]; found {
				return nil, fmt.Errorf("jobs %d and %d have duplicate output %q; specify unique out names", previous, i+1, path)
			}
			owners[key] = i + 1
		}
		plans[i] = plannedJob{prompt: prompt, paths: paths, args: args}
	}
	return plans, nil
}

type batchResult struct {
	Index   int            `json:"index"`
	OK      bool           `json:"ok"`
	Skipped bool           `json:"skipped,omitempty"`
	Data    map[string]any `json:"data,omitempty"`
	Error   string         `json:"error,omitempty"`
}

func executeBatch(plans []plannedJob, concurrency int, failFast bool) []batchResult {
	results := make([]batchResult, len(plans))
	var wg sync.WaitGroup
	var mu sync.Mutex
	next, stopped := 0, false
	for range min(concurrency, len(plans)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				// Claim work and record failures under the same lock. No queued
				// send can unblock after the last available worker fails.
				mu.Lock()
				if stopped || next == len(plans) {
					mu.Unlock()
					return
				}
				i := next
				next++
				mu.Unlock()

				job := plans[i]
				data, err := generateTo(job.prompt, job.paths, job.args)
				if err != nil && failFast {
					mu.Lock()
					stopped = true
					mu.Unlock()
				}
				results[i] = batchResult{Index: i + 1, OK: err == nil, Data: data}
				if err != nil {
					results[i].Error = err.Error()
				}
			}
		}()
	}
	wg.Wait()
	for i := next; i < len(plans); i++ {
		results[i] = batchResult{Index: i + 1, Skipped: true}
	}
	return results
}
