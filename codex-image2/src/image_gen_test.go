package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func useTestProvider(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	for _, key := range []string{"APPDATA", "HOME", "XDG_CONFIG_HOME", "USERPROFILE"} {
		t.Setenv(key, t.TempDir())
	}
	t.Setenv("CODEX_API_URL", s.URL)
	t.Setenv("CODEX_API_KEY", "synthetic-key")
	return s
}

func testFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDryRunCannotBeSwallowed(t *testing.T) {
	var calls atomic.Int32
	useTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(400)
	})
	dir := t.TempDir()
	input := testFile(t, "input.png", string(testPNG(t)))
	jobs := testFile(t, "jobs.jsonl", "{\"prompt\":\"test\"}")
	for _, tc := range []struct {
		run  func([]string) error
		args []string
	}{
		{runGenerate, []string{"--prompt", "test"}},
		{runEdit, []string{"--prompt", "test", "--image", input}},
		{runBatch, []string{"--input", jobs}},
	} {
		args := append(tc.args, "--out-dir", dir)
		for _, bad := range []string{"extra", "--model", "--out-dir", "--"} {
			if err := tc.run(append(args, bad, "--dry-run")); err == nil {
				t.Errorf("accepted %q before --dry-run", bad)
			}
		}
		if err := tc.run(append(args, "--dry-run")); err != nil {
			t.Fatal(err)
		}
		if err := tc.run(append(args, "--dry-run", "--dry-run=false")); err == nil {
			t.Fatal("conflicting dry-run flags accepted")
		}
	}
	if err := runGenerate([]string{"--prompt", "test", "--out", "--dry-run"}); err == nil {
		t.Fatal("missing output path accepted")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) > 0 || calls.Load() != 0 {
		t.Fatal("unexpected side effects", files, err, calls.Load())
	}
}

func TestPaidRequestsDefaultToOneAttempt(t *testing.T) {
	for _, status := range []int{524, 504, 429, 307, 0} {
		var calls atomic.Int32
		useTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if status == 0 {
				select {
				case <-r.Context().Done():
				case <-time.After(time.Second):
				}
				return
			}
			w.Header().Set("Location", "/again")
			w.WriteHeader(status)
		})
		argv := []string{"--model", "test", "--prompt", "test", "--out-dir", t.TempDir()}
		if status == 0 {
			argv = append(argv, "--timeout", "0.25")
		}
		if err := runGenerate(argv); err == nil || calls.Load() != 1 {
			t.Fatalf("status %d: %v, requests=%d", status, err, calls.Load())
		}
	}
}

func TestRetriesRequireExplicitOptIn(t *testing.T) {
	var calls atomic.Int32
	useTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(524)
	})
	args := []string{"--model", "fixed", "--prompt", "edit", "--image", testFile(t, "in.png", string(testPNG(t))), "--out-dir", t.TempDir()}
	if err := runEdit(args); err == nil || calls.Load() != 1 {
		t.Fatal(err, calls.Load())
	}
	calls.Store(0)
	if err := runEdit(append(args, "--max-attempts", "2")); err == nil || calls.Load() != 2 {
		t.Fatal(err, calls.Load())
	}
}

func TestImageValidation(t *testing.T) {
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	webp, err := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
	if err != nil {
		t.Fatal(err)
	}
	good := testPNG(t)
	for mime, data := range map[string][]byte{"image/png": good, "image/jpeg": jpg.Bytes(), "image/webp": webp} {
		if got, err := validateImage(data); err != nil || got != mime {
			t.Errorf("expected %s, got %s: %v", mime, got, err)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		if r.URL.Path == "/valid" {
			w.Write(good)
			return
		}
		w.Write([]byte("<html>error</html>"))
	}))
	defer server.Close()
	valid := map[string]string{"url": server.URL + "/valid"}
	for _, bad := range []map[string]string{
		{"b64_json": "SGVsbG8="},
		{"b64_json": base64.StdEncoding.EncodeToString(good[:len(good)-8])},
		{"url": server.URL + "/invalid"},
	} {
		raw, _ := json.Marshal(map[string]any{"data": []map[string]string{valid, bad}})
		dir := t.TempDir()
		_, err := finishImages(raw, outputPaths("test.png", dir, "test", 2), commonArgs{timeout: time.Second})
		if err == nil || !strings.Contains(err.Error(), "image 2") {
			t.Fatal("invalid image should reject entire response", err)
		}
		if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
			t.Fatal("partial output", files, err)
		}
	}
}

func TestExclusiveOutputCreation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "same.png")
	paths := []string{path}
	if err := checkOutputs(paths, false); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	images := [][]byte{testPNG(t)}
	if _, err := saveImages(images, paths, false); err == nil {
		t.Fatal("overwrote a file created after preflight")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "original" {
		t.Fatal("original changed", err)
	}
	if _, err := saveImages(images, paths, true); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, images[0]) {
		t.Fatal("force failed", err)
	}
}
