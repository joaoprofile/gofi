package sources

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeGitHub spins up an httptest.Server that mimics the two GitHub endpoints
// the Client uses: /repos/.../commits/<ref> and /repos/.../tarball/<sha>.
func fakeGitHub(t *testing.T, sha string, files map[string]string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/commits/"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"sha":"` + sha + `"}`))
		case strings.Contains(r.URL.Path, "/tarball/"):
			tarball := buildTarGz(t, "owner-repo-"+sha[:7], files)
			w.Header().Set("Content-Type", "application/x-gzip")
			_, _ = w.Write(tarball)
		default:
			http.NotFound(w, r)
		}
	})
	return httptest.NewServer(mux)
}

func buildTarGz(t *testing.T, topDir string, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)

	// top-level directory entry
	if err := tw.WriteHeader(&tar.Header{Name: topDir + "/", Typeflag: tar.TypeDir, Mode: 0755}); err != nil {
		t.Fatal(err)
	}
	for path, content := range files {
		full := topDir + "/" + path
		if err := tw.WriteHeader(&tar.Header{
			Name:     full,
			Mode:     0644,
			Size:     int64(len(content)),
			Typeflag: tar.TypeReg,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestClient_Resolve(t *testing.T) {
	srv := fakeGitHub(t, "1234567890abcdef1234567890abcdef12345678", nil)
	defer srv.Close()

	c, err := NewClient(&Cache{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	c.BaseURL, c.GitURL, c.FilesURL = srv.URL, srv.URL, srv.URL

	r, err := Parse("github.com/owner/repo@v0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := c.Resolve(r)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if resolved.Ref != "1234567890abcdef1234567890abcdef12345678" {
		t.Errorf("unexpected sha: %s", resolved.Ref)
	}
}

func TestClient_FetchTarball(t *testing.T) {
	files := map[string]string{
		".claude/CLAUDE.md":               "# CLAUDE\n",
		".claude/commands/gofi-spec.md":   "skill content\n",
		".claude/knowledge/shared/glo.md": "glossary\n",
	}
	sha := "1234567890abcdef1234567890abcdef12345678"
	srv := fakeGitHub(t, sha, files)
	defer srv.Close()

	c, err := NewClient(&Cache{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	c.BaseURL, c.GitURL, c.FilesURL = srv.URL, srv.URL, srv.URL

	r, err := Parse("github.com/owner/repo@" + sha)
	if err != nil {
		t.Fatal(err)
	}
	dest, err := c.FetchTarball(r)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}

	// files must exist with no top-level dir
	for p, want := range files {
		got, err := os.ReadFile(filepath.Join(dest, p))
		if err != nil {
			t.Errorf("missing %s: %v", p, err)
			continue
		}
		if string(got) != want {
			t.Errorf("%s: got %q want %q", p, got, want)
		}
	}

	// second call hits cache (no extra HTTP)
	dest2, err := c.FetchTarball(r)
	if err != nil {
		t.Fatalf("fetch (cache): %v", err)
	}
	if dest2 != dest {
		t.Errorf("cache miss on second fetch")
	}
}

func TestClient_Resolve_HTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Not Found", http.StatusNotFound)
	}))
	defer srv.Close()

	c, err := NewClient(&Cache{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	c.BaseURL, c.GitURL, c.FilesURL = srv.URL, srv.URL, srv.URL
	r, _ := Parse("github.com/owner/repo@nonexistent")
	if _, err := c.Resolve(r); err == nil {
		t.Fatal("expected error on 404")
	}
}

// publicGitHub serves a repository the way git and the browser read it, and
// an API whose quota is spent.
func publicGitHub(t *testing.T, files map[string]string) *Client {
	t.Helper()
	t.Setenv("GOFI_GITHUB_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	pkt := func(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }
	refs := pkt("# service=git-upload-pack\n") + "0000" +
		pkt(strings.Repeat("1", 40)+" HEAD\x00symref=HEAD:refs/heads/main agent=git/github\n") +
		pkt(strings.Repeat("1", 40)+" refs/heads/main\n") +
		pkt(strings.Repeat("5", 40)+" refs/tags/gofi/v0.10.0\n") +
		pkt(strings.Repeat("6", 40)+" refs/tags/gofi/v0.11.0-rc.1\n") +
		pkt(strings.Repeat("2", 40)+" refs/tags/gofi/v0.2.0\n") +
		pkt(strings.Repeat("7", 40)+" refs/tags/gofi/v0.9.1\n") +
		pkt(strings.Repeat("8", 40)+" refs/tags/netx/v0.12.0\n") +
		pkt(strings.Repeat("3", 40)+" refs/tags/v0.8.1\n") +
		pkt(strings.Repeat("4", 40)+" refs/tags/v0.8.1^{}\n") + "0000"
	mux := http.NewServeMux()
	mux.HandleFunc("/owner/repo.git/info/refs", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(refs)) })
	mux.HandleFunc("/owner/repo/tar.gz/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(buildTarGz(t, "repo-sha", files))
	})
	mux.HandleFunc("/repos/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", "1798819942")
		http.Error(w, `{"message":"API rate limit exceeded"}`, http.StatusForbidden)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c, err := NewClient(&Cache{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	c.BaseURL, c.GitURL, c.FilesURL = srv.URL, srv.URL, srv.URL
	return c
}

// A new project starts from the newest SDK on GitHub: by number, not by text,
// of that module only, and never a pre-release. It costs no API quota either.
func TestLatestReleaseIsTheHighestStableTagOfTheModule(t *testing.T) {
	c := publicGitHub(t, nil)
	r, _ := Parse("github.com/owner/repo@gofi/v0.2.0")
	if got, err := c.LatestRelease(r, "gofi/"); err != nil || got != "v0.10.0" {
		t.Errorf("latest gofi/ = %q, %v; want v0.10.0", got, err)
	}
	// A token is for the API: the public list answers the same with one.
	c.Token = "x"
	if got, err := c.LatestRelease(r, "gofi/"); err != nil || got != "v0.10.0" {
		t.Errorf("latest gofi/ with a token = %q, %v; want v0.10.0", got, err)
	}
	if got, err := c.LatestRelease(r, "obs/"); err == nil {
		t.Errorf("a module without releases answers %q", got)
	}
	r.Repo = "missing"
	if got, err := c.LatestRelease(r, "gofi/"); err == nil {
		t.Errorf("a repository that does not answer gives %q", got)
	}
}

// A new project in an office behind one address finds the API's quota spent:
// a public repository is fetched all the same, and an annotated tag gives its
// commit, which is what the binary compares itself to.
func TestAPublicSourceNeedsNoneOfTheAPIQuota(t *testing.T) {
	c := publicGitHub(t, map[string]string{"ai/AGENTS.md": "# AGENTS\n"})
	for ref, sha := range map[string]string{"main": "1", "gofi/v0.2.0": "2", "v0.8.1": "4"} {
		r, _ := Parse("github.com/owner/repo@" + ref)
		got, err := c.Resolve(r)
		if err != nil || got.Ref != strings.Repeat(sha, 40) {
			t.Errorf("%s resolves to %q, %v", ref, got.Ref, err)
			continue
		}
		dir, err := c.FetchTarball(got)
		if err != nil {
			t.Errorf("%s: %v", ref, err)
			continue
		}
		if raw, err := os.ReadFile(filepath.Join(dir, "ai", "AGENTS.md")); err != nil || string(raw) != "# AGENTS\n" {
			t.Errorf("%s: the files were not extracted: %q, %v", ref, raw, err)
		}
	}
}

func TestASpentQuotaSaysWhenItIsBack(t *testing.T) {
	c := publicGitHub(t, nil)
	r, _ := Parse("github.com/owner/private@main")
	_, err := c.Resolve(r)
	if err == nil || !strings.Contains(err.Error(), time.Unix(1798819942, 0).Format("15:04")) || !strings.Contains(err.Error(), "GITHUB_TOKEN") {
		t.Fatalf("the error does not say what to do: %v", err)
	}
}
