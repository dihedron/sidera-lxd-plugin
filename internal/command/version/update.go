package version

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/dihedron/sidereal/pkg/semver"
)

// maxAnswer bounds the answer: the one for 3.2.0, with its 39 assets, is 68 KB.
const maxAnswer = 1 << 20

// releaseURL and timeout are variables for the tests.
var (
	releaseURL = "https://api.github.com/repos/dihedron/sidereal-lxd-plugin/releases/latest"
	timeout    = 5 * time.Second
)

// latest asks GitHub for the version of the latest release. The answer is not
// trusted: it is read up to 1 MiB, only tag_name is used and it must be
// MAJOR.MINOR.PATCH, and no error carries any of its text, since errors are
// printed. No redirect is followed.
func latest(ctx context.Context) (semver.Version, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releaseURL, nil)
	if err != nil {
		return semver.Version{}, fmt.Errorf("update check: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "sidereal-lxd")
	client := &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return semver.Version{}, fmt.Errorf("update check: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return semver.Version{}, fmt.Errorf("update check: GitHub answered %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return semver.Version{}, fmt.Errorf("update check: %w", err)
	}
	if len(body) > maxAnswer {
		return semver.Version{}, errors.New("update check: the answer is larger than 1 MiB")
	}
	var release struct {
		Tag string `json:"tag_name"`
	}
	if err := json.Unmarshal(body, &release); err != nil {
		return semver.Version{}, errors.New("update check: the answer is not understood")
	}
	v, err := semver.ParseVersion(release.Tag)
	if err != nil {
		return semver.Version{}, errors.New("update check: the latest release has no version of the form MAJOR.MINOR.PATCH")
	}
	return v, nil
}
