package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The cover tools read GIF, JPEG and PNG in the binary, not only in a test: the
// image formats a program reads are the ones linked into it, and the tests in
// tools/ link in decoders of their own, so they pass without the binary having
// any.
func TestBinaryReadsCovers(t *testing.T) {
	t.Parallel()

	bin := filepath.Join(t.TempDir(), "abs-mcp")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("building abs-mcp: %v\n%s", err, out)
	}

	picture := image.NewRGBA(image.Rect(0, 0, 500, 500))
	for format, encode := range map[string]func(io.Writer) error{
		"gif":  func(w io.Writer) error { return gif.Encode(w, picture, nil) },
		"jpeg": func(w io.Writer) error { return jpeg.Encode(w, picture, nil) },
		"png":  func(w io.Writer) error { return png.Encode(w, picture) },
	} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()

			var cover bytes.Buffer
			if err := encode(&cover); err != nil {
				t.Fatal(err)
			}
			answer := func(contentType string, body []byte) http.HandlerFunc {
				return func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", contentType)
					_, _ = w.Write(body)
				}
			}
			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/libraries", answer("application/json", []byte(`{"libraries":[{"id":"lib1","name":"Books","mediaType":"book"}]}`)))
			mux.HandleFunc("GET /api/libraries/lib1/items", answer("application/json", []byte(`{"results":[{"id":"i1","libraryId":"lib1","mediaType":"book","media":{"metadata":{"title":"Dune"},"coverPath":"/cover"}}],"total":1,"limit":500,"page":0}`)))
			mux.HandleFunc("GET /api/items/i1/cover", answer("image/"+format, cover.Bytes()))
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)

			cmd := exec.CommandContext(t.Context(), bin, "serve", "--toolsets", "all")
			cmd.Dir = t.TempDir()
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + cmd.Dir, "ABS_SERVER=" + srv.URL, "ABS_TOKEN=test"}
			session, err := mcp.NewClient(&mcp.Implementation{Name: "binary-test", Version: "0"}, nil).Connect(t.Context(), &mcp.CommandTransport{Command: cmd}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = session.Close() }()

			// banner decodes the whole picture as well as its header
			res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "audit_covers", Arguments: map[string]any{"banner": true}})
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(res.StructuredContent)
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Checked int `json:"covers_checked"`
				Skipped int `json:"skipped"`
			}
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if res.IsError || got.Checked != 1 || got.Skipped != 0 {
				t.Errorf("a %s cover = %s %v, want it checked and not skipped", format, raw, res.Content)
			}
		})
	}
}
