package snapshot

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/fwilhe2/kaetzli/go/internal/attest"
)

// A mirror is a directory, read as file:///path or served over plain HTTP, that holds
// snapshots under the paths GitHub has them at, and two files GitHub does not have there:
//
//	latest                                 the newest snapshot's name
//	download/<name>/SHA256SUMS.sigstore.json   the attestation of SHA256SUMS
//
// The attestation verifies offline, so a mirror needs no more trust than the network does:
// whoever carries or serves it can withhold a snapshot, not alter one.

// savedBundle is the attestation's name beside SHA256SUMS in a mirror.
const savedBundle = "SHA256SUMS.sigstore.json"

// home is whose CI signs the snapshots a mirror holds.
const home = "fwilhe2/kaetzli"

var launcherRE = regexp.MustCompile(`^kaetzli-(linux|darwin)-[a-z0-9_]+$`)

// mirrorLatest reads the name in a mirror's latest file.
func mirrorLatest(resp *http.Response, url string) (string, error) {
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: %s", url, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 256))
	if err != nil {
		return "", err
	}
	name := strings.TrimSpace(string(b))
	if !IsName(name) {
		return "", fmt.Errorf("%s names %q, which is not a snapshot", url, name)
	}
	return name, nil
}

// savedAttestation verifies sums with the bundle a mirror has beside it.
func (c *Client) savedAttestation(name string, sums []byte) (json.RawMessage, error) {
	var b bytes.Buffer
	if err := c.get(c.Base+"/download/"+name+"/"+savedBundle, &b); err != nil {
		return nil, fmt.Errorf("no saved attestation (`kaetzli mirror` writes one): %w", err)
	}
	return verified([]json.RawMessage{b.Bytes()}, sums, attest.ForRepo(home))
}

// Mirror copies what arch boots of snapshot name into the mirror at dir, with every
// launcher and the attestation. SHA256SUMS is verified before anything is written, each
// file before it gets its name, and SHA256SUMS and latest come last, so an interrupted
// copy is not offered, and running it again completes it.
func (c *Client) Mirror(dir, name, arch string, log io.Writer) error {
	if !IsName(name) {
		return fmt.Errorf("%q is not a snapshot name", name)
	}
	if c.Attest == nil {
		return errors.New("a mirror holds the attestation too, and there is none to check")
	}
	sumsData, sums, wanted, bundle, err := c.open(name, arch, log)
	if err != nil {
		return err
	}
	assets := []string{}
	for a := range sums {
		if _, boots := wanted[a]; boots || launcherRE.MatchString(a) {
			assets = append(assets, a)
		}
	}
	sort.Strings(assets)

	at := filepath.Join(dir, "download", name)
	if err := os.MkdirAll(at, 0o755); err != nil {
		return err
	}
	for _, a := range assets {
		dst := filepath.Join(at, a)
		if got, err := fileSum(dst); err == nil && got == sums[a] {
			fmt.Fprintf(log, "   %s (there already)\n", a)
			continue
		}
		fmt.Fprintf(log, "   %s\n", a)
		if err := c.download(name, a, sums[a], dst+".part"); err != nil {
			_ = os.Remove(dst + ".part")
			return err
		}
		if err := os.Rename(dst+".part", dst); err != nil {
			return err
		}
	}
	if err := replace(filepath.Join(at, savedBundle), bundle); err != nil {
		return err
	}
	if err := replace(filepath.Join(at, "SHA256SUMS"), sumsData); err != nil {
		return err
	}
	entries, err := os.ReadDir(filepath.Join(dir, "download"))
	if err != nil {
		return err
	}
	newest := name
	for _, e := range entries {
		if _, err := os.Stat(filepath.Join(dir, "download", e.Name(), "SHA256SUMS")); err == nil && IsName(e.Name()) && e.Name() > newest {
			newest = e.Name()
		}
	}
	return replace(filepath.Join(dir, "latest"), []byte(newest+"\n"))
}

func replace(path string, data []byte) error {
	if err := os.WriteFile(path+".part", data, 0o644); err != nil {
		return err
	}
	return os.Rename(path+".part", path)
}
