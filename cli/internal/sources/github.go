package sources

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-git/go-git/v5/plumbing/protocol/packp"

	"github.com/joaoprofile/gofi/cli/internal/i18n"
)

// Client fetches sources from GitHub. Without a token a public repository is
// read where git and the browser read it, which GitHub does not meter: the API
// grants an address 60 anonymous calls an hour, shared by all who are behind
// it. The API answers for the rest — a token, a private repository, a ref that
// is a bare commit.
type Client struct {
	BaseURL   string       // the API; default: https://api.github.com
	GitURL    string       // the repositories; default: https://github.com
	FilesURL  string       // their tarballs; default: https://codeload.github.com
	Token     string       // default: $GOFI_GITHUB_TOKEN, then $GITHUB_TOKEN
	HTTP      *http.Client // default: 30s timeout
	UserAgent string       // default: gofi-cli
	Cache     *Cache       // required
}

// NewClient constructs a Client with sensible defaults. Cache is required.
func NewClient(cache *Cache) (*Client, error) {
	if cache == nil {
		return nil, errors.New("cache is required")
	}
	token := os.Getenv("GOFI_GITHUB_TOKEN")
	if token == "" {
		token = os.Getenv("GITHUB_TOKEN")
	}
	return &Client{
		BaseURL:   "https://api.github.com",
		GitURL:    "https://github.com",
		FilesURL:  "https://codeload.github.com",
		Token:     token,
		HTTP:      &http.Client{Timeout: 30 * time.Second},
		UserAgent: "gofi-cli",
		Cache:     cache,
	}, nil
}

// Resolve looks up the commit SHA for r.Ref and returns a new Ref with the SHA
// substituted in. Tags, branches and SHAs all work.
func (c *Client) Resolve(r Ref) (Ref, error) {
	if sha := c.advertised(r); sha != "" {
		return r.WithRef(sha), nil
	}
	url := fmt.Sprintf("%s/repos/%s/%s/commits/%s", c.BaseURL, r.Owner, r.Repo, r.Ref)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return Ref{}, err
	}
	c.applyHeaders(req)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Ref{}, fmt.Errorf("github resolve %s: %w", r, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Ref{}, fmt.Errorf("github resolve %s: %w", r, refused(resp))
	}
	var payload struct {
		SHA string `json:"sha"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return Ref{}, fmt.Errorf("github resolve %s: decode: %w", r, err)
	}
	if payload.SHA == "" {
		return Ref{}, fmt.Errorf("github resolve %s: empty sha", r)
	}
	return r.WithRef(payload.SHA), nil
}

// FetchTarball ensures r (already resolved to a SHA) is available in the
// cache, downloading and extracting the GitHub tarball if necessary. Returns
// the absolute path of the extracted directory.
func (c *Client) FetchTarball(resolved Ref) (string, error) {
	dest := c.Cache.SourcePath(resolved)
	if c.Cache.HasSource(resolved) {
		return dest, nil
	}
	if err := c.Cache.EnsureRoot(); err != nil {
		return "", err
	}
	if err := c.FetchTarballTo(resolved, dest); err != nil {
		return "", err
	}
	return dest, nil
}

// FetchTarballTo downloads and extracts the GitHub tarball for resolved into
// dest unconditionally. Any pre-existing content at dest is removed first so
// callers can use this to refresh a flat checkout (e.g. .gofi/gofi-sdk-<lang>/)
// without dealing with leftover files from the previous SHA. Extraction goes
// through a sibling .tmp dir and renames into place for atomicity.
func (c *Client) FetchTarballTo(resolved Ref, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}

	resp, err := c.openTarball(resolved)
	if err != nil {
		return fmt.Errorf("github tarball %s: %w", resolved, err)
	}
	defer resp.Body.Close()

	tmpDir := dest + ".tmp"
	_ = os.RemoveAll(tmpDir)
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return err
	}
	if err := extractTarGz(resp.Body, tmpDir, true); err != nil {
		_ = os.RemoveAll(tmpDir)
		return fmt.Errorf("extract tarball: %w", err)
	}
	_ = os.RemoveAll(dest)
	if err := os.Rename(tmpDir, dest); err != nil {
		_ = os.RemoveAll(tmpDir)
		return fmt.Errorf("install %s: %w", dest, err)
	}
	return nil
}

// advertised is the commit a tag or a branch of a public repository points to,
// as the repository lists it to git, and "" when the list does not say.
func (c *Client) advertised(r Ref) string {
	if c.Token != "" {
		return ""
	}
	refs, err := c.refs(r)
	if err != nil {
		return ""
	}
	tag := "refs/tags/" + r.Ref
	// An annotated tag is an object of its own: the commit is what it peels to.
	if h, ok := refs.Peeled[tag]; ok {
		return h.String()
	}
	for _, name := range []string{tag, "refs/heads/" + r.Ref} {
		if h, ok := refs.References[name]; ok {
			return h.String()
		}
	}
	return ""
}

// refs is the list of branches and tags a public repository gives to git.
func (c *Client) refs(r Ref) (*packp.AdvRefs, error) {
	resp, err := c.get(fmt.Sprintf("%s/%s/%s.git/info/refs?service=git-upload-pack", c.GitURL, r.Owner, r.Repo))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	refs := packp.NewAdvRefs()
	if err := refs.Decode(resp.Body); err != nil {
		return nil, err
	}
	return refs, nil
}

// LatestRelease is the highest version among the tags prefix+"vX.Y.Z" of a
// public repository, e.g. "v0.3.0" for the prefix "gofi/". Pre-releases are
// left out. r.Ref is not read.
func (c *Client) LatestRelease(r Ref, prefix string) (string, error) {
	refs, err := c.refs(r)
	if err != nil {
		return "", fmt.Errorf("github tags of %s/%s: %w", r.Owner, r.Repo, err)
	}
	latest, highest := "", []int(nil)
	for name := range refs.References {
		tag, ok := strings.CutPrefix(name, "refs/tags/"+prefix)
		if !ok {
			continue
		}
		if v := releaseNumbers(tag); v != nil && slices.Compare(v, highest) > 0 {
			latest, highest = tag, v
		}
	}
	if latest == "" {
		return "", fmt.Errorf("github tags of %s/%s: no release %svX.Y.Z", r.Owner, r.Repo, prefix)
	}
	return latest, nil
}

var release = regexp.MustCompile(`^v(\d{1,9})\.(\d{1,9})\.(\d{1,9})$`)

// releaseNumbers is X, Y and Z of "vX.Y.Z", nil when tag is not a release.
func releaseNumbers(tag string) []int {
	m := release.FindStringSubmatch(tag)
	if m == nil {
		return nil
	}
	out := make([]int, 3)
	for i := range out {
		out[i], _ = strconv.Atoi(m[i+1])
	}
	return out
}

// openTarball starts the download of a commit's tarball.
func (c *Client) openTarball(r Ref) (*http.Response, error) {
	if c.Token == "" {
		if resp, err := c.get(fmt.Sprintf("%s/%s/%s/tar.gz/%s", c.FilesURL, r.Owner, r.Repo, r.Ref)); err == nil {
			if resp.StatusCode == http.StatusOK {
				return resp, nil
			}
			resp.Body.Close()
		}
	}
	req, err := http.NewRequest("GET", fmt.Sprintf("%s/repos/%s/%s/tarball/%s", c.BaseURL, r.Owner, r.Repo, r.Ref), nil)
	if err != nil {
		return nil, err
	}
	c.applyHeaders(req)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, refused(resp)
	}
	return resp, nil
}

func (c *Client) get(url string) (*http.Response, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	return c.HTTP.Do(req)
}

// refused is the error of an API answer other than 200. A spent quota says
// when it is back and how to have a larger one, instead of the raw answer.
func refused(resp *http.Response) error {
	if resp.Header.Get("X-RateLimit-Remaining") == "0" {
		if at, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			return errors.New(i18n.T("sources.rate_limit", time.Unix(at, 0).Format("15:04")))
		}
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(body))
}

func (c *Client) applyHeaders(req *http.Request) {
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", c.UserAgent)
}

// extractTarGz reads a gzip+tar stream and writes regular files and
// directories under dest. When stripFirst is true, the first path component of
// every entry is dropped (GitHub tarballs always start with a single top-level
// directory like "owner-repo-sha7/").
func extractTarGz(src io.Reader, dest string, stripFirst bool) error {
	gz, err := gzip.NewReader(src)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := h.Name
		if stripFirst {
			parts := strings.SplitN(filepath.ToSlash(name), "/", 2)
			if len(parts) < 2 {
				continue // top-level only — the wrapping dir
			}
			name = parts[1]
		}
		if name == "" {
			continue
		}
		// guard against zip-slip
		target := filepath.Join(dest, name)
		if !strings.HasPrefix(target, filepath.Clean(dest)+string(os.PathSeparator)) && target != dest {
			return fmt.Errorf("tar entry escapes destination: %s", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, os.FileMode(h.Mode)&0o777)
			if err != nil {
				return err
			}
			if _, err := io.Copy(f, tr); err != nil {
				_ = f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
		case tar.TypeSymlink, tar.TypeXGlobalHeader:
			// skip — not needed for source distribution
		}
	}
}
