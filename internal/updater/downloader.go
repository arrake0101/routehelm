package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"routehelm/internal/config"
)

const (
	MaxDownloadBytes int64 = 512 << 20 // 512 MiB hard safety cap against disk exhaustion

	// betaChannelTag is the rolling prerelease that always carries the current
	// beta-channel manifest. GitHub's "releases/latest" alias only resolves to
	// non-prerelease releases, so beta needs its own stable tag.
	betaChannelTag = "beta"
)

// DefaultRepoBase is the canonical GitHub repository hosting official release
// artifacts. It is a var (not a const) so release builds can rebake it from
// ${{ github.repository }} via -ldflags, keeping forks and repo moves working.
var DefaultRepoBase = "https://github.com/arrake0101/routehelm"

type ManifestHTTPError struct {
	StatusCode int
	URL        string
}

func (e *ManifestHTTPError) Error() string {
	return fmt.Sprintf("manifest request returned HTTP %d", e.StatusCode)
}

func normalizeChannel(ch string) string {
	switch strings.ToLower(strings.TrimSpace(ch)) {
	case "beta":
		return "beta"
	default:
		return "stable"
	}
}

func ResolveManifestURL(cfg config.UpdaterSettings) string {
	ch := normalizeChannel(cfg.Channel)
	if mirror := strings.TrimRight(strings.TrimSpace(cfg.MirrorURL), "/"); mirror != "" {
		if strings.HasSuffix(mirror, "/releases") {
			return fmt.Sprintf("%s/%s/manifest.json", mirror, ch)
		}
		return fmt.Sprintf("%s/releases/%s/manifest.json", mirror, ch)
	}
	if env := strings.TrimRight(strings.TrimSpace(os.Getenv("ROUTEHELM_UPDATER_URL")), "/"); env != "" {
		return fmt.Sprintf("%s/%s/manifest.json", env, ch)
	}
	base := strings.TrimRight(strings.TrimSpace(DefaultRepoBase), "/")
	if ch == "beta" {
		// GitHub's releases/latest alias never resolves to a prerelease, so the
		// beta channel reads from a dedicated rolling "beta" tag instead.
		return fmt.Sprintf("%s/releases/download/%s/latest.json", base, betaChannelTag)
	}
	// GitHub Release assets are flat: a "{channel}/manifest.json" path can never
	// exist as an asset name. The stable manifest is published as "latest.json"
	// on the latest non-prerelease release.
	return fmt.Sprintf("%s/releases/latest/download/latest.json", base)
}

func ResolveAssetURL(cfg config.UpdaterSettings, rawAssetURL string) string {
	raw := strings.TrimSpace(rawAssetURL)
	if raw == "" {
		return ""
	}
	if mirror := strings.TrimRight(strings.TrimSpace(cfg.MirrorURL), "/"); mirror != "" {
		if strings.HasPrefix(raw, mirror+"/") {
			return raw
		}
		if idx := strings.Index(raw, "/releases/"); idx >= 0 {
			suffix := raw[idx:] // begins with /releases/...
			if strings.HasSuffix(mirror, "/releases") {
				return strings.TrimSuffix(mirror, "/releases") + suffix
			}
			return mirror + suffix
		}
	}
	if strings.HasPrefix(raw, "/") {
		if mURL, err := url.Parse(ResolveManifestURL(cfg)); err == nil {
			return mURL.Scheme + "://" + mURL.Host + raw
		}
	}
	return raw
}

func FetchManifest(ctx context.Context, client *http.Client, cfg config.UpdaterSettings) (Manifest, error) {
	manifestURL := ResolveManifestURL(cfg)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL, nil)
	if err != nil {
		return Manifest{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "RouteHelm-Updater/"+CurrentAppVersion())

	resp, err := client.Do(req)
	if err != nil {
		return Manifest{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Manifest{}, &ManifestHTTPError{StatusCode: resp.StatusCode, URL: manifestURL}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return Manifest{}, err
	}
	var m Manifest
	if err := json.Unmarshal(body, &m); err != nil {
		return Manifest{}, fmt.Errorf("%w: %v", ErrInvalidManifest, err)
	}
	if strings.TrimSpace(m.Version) == "" || len(m.Assets) == 0 {
		return Manifest{}, fmt.Errorf("%w: missing version or assets", ErrInvalidManifest)
	}
	if _, err := ParseSemver(m.Version); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// DownloadResumable downloads assetURL into partPath using HTTP Range resume when .part exists.
func DownloadResumable(
	ctx context.Context,
	client *http.Client,
	assetURL string,
	partPath string,
	expectedSize int64,
	onProgress func(downloaded, total int64),
) error {
	if expectedSize > MaxDownloadBytes {
		return fmt.Errorf("%w: manifest asset size %d exceeds max limit %d", ErrInvalidManifest, expectedSize, MaxDownloadBytes)
	}
	maxBytes := MaxDownloadBytes
	if expectedSize > 0 {
		maxBytes = expectedSize
	}

	if err := os.MkdirAll(filepath.Dir(partPath), 0o700); err != nil {
		return err
	}

	var offset int64
	if st, err := os.Stat(partPath); err == nil {
		offset = st.Size()
		if expectedSize > 0 && offset == expectedSize {
			if onProgress != nil {
				onProgress(offset, expectedSize)
			}
			return nil
		}
		if expectedSize > 0 && offset > expectedSize {
			_ = os.Remove(partPath)
			offset = 0
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, assetURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "RouteHelm-Updater/"+CurrentAppVersion())
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}

	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return ErrDownloadCanceled
		}
		return err
	}
	defer resp.Body.Close()

	var f *os.File
	total := expectedSize

	switch resp.StatusCode {
	case http.StatusPartialContent:
		crStart, crTotal, ok := parseContentRange(resp.Header.Get("Content-Range"))
		if !ok || crStart != offset {
			return fmt.Errorf("unexpected Content-Range %q for offset %d", resp.Header.Get("Content-Range"), offset)
		}
		if crTotal > 0 {
			total = crTotal
		}
		f, err = os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
	case http.StatusOK:
		offset = 0
		if resp.ContentLength > 0 {
			total = resp.ContentLength
		}
		f, err = os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
	case http.StatusRequestedRangeNotSatisfiable:
		_ = os.Remove(partPath)
		return fmt.Errorf("server rejected Range bytes=%d- (HTTP 416)", offset)
	default:
		return fmt.Errorf("asset download returned HTTP %d", resp.StatusCode)
	}
	defer f.Close()

	if total > maxBytes {
		return fmt.Errorf("%w: asset size %d exceeds limit %d", ErrDigestMismatch, total, maxBytes)
	}
	downloaded := offset
	if onProgress != nil {
		onProgress(downloaded, total)
	}

	buf := make([]byte, 16*1024)
	lastEmit := time.Now()
	for {
		if ctx.Err() != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				return ErrDownloadCanceled
			}
			return ctx.Err()
		}
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if downloaded+int64(n) > maxBytes {
				_ = f.Close()
				_ = os.Remove(partPath)
				return fmt.Errorf("%w: download exceeded maximum allowed size (%d bytes)", ErrDigestMismatch, maxBytes)
			}
			wn, werr := f.Write(buf[:n])
			if werr != nil {
				return werr
			}
			if wn != n {
				return io.ErrShortWrite
			}
			downloaded += int64(wn)
			if onProgress != nil && time.Since(lastEmit) >= 60*time.Millisecond {
				lastEmit = time.Now()
				onProgress(downloaded, total)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				return ErrDownloadCanceled
			}
			return rerr
		}
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if onProgress != nil {
		onProgress(downloaded, total)
	}
	return nil
}

func parseContentRange(hdr string) (start int64, total int64, ok bool) {
	s := strings.TrimSpace(hdr)
	if !strings.HasPrefix(s, "bytes ") {
		return 0, 0, false
	}
	s = strings.TrimPrefix(s, "bytes ")
	slash := strings.IndexByte(s, '/')
	if slash < 0 {
		return 0, 0, false
	}
	rangePart := s[:slash]
	totalPart := s[slash+1:]
	dash := strings.IndexByte(rangePart, '-')
	if dash < 0 {
		return 0, 0, false
	}
	st, err := strconv.ParseInt(rangePart[:dash], 10, 64)
	if err != nil {
		return 0, 0, false
	}
	var tot int64
	if totalPart != "*" {
		tot, err = strconv.ParseInt(totalPart, 10, 64)
		if err != nil {
			return 0, 0, false
		}
	}
	return st, tot, true
}
