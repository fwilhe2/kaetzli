package snapshot

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const older = "20261103.000000-1"

// signed stands in for GitHub's attestations: the bundle every SHA256SUMS gets.
func signed(string, []byte) (json.RawMessage, error) { return json.RawMessage(`{"signed":true}`), nil }

// mirrored is a mirror directory with one snapshot of a source whose files are these.
func mirrored(t *testing.T, dir, snap, arch string, files map[string]string) {
	t.Helper()
	c := New(serve(t, snap, files, "").URL)
	c.Attest = signed
	if err := c.Mirror(dir, snap, arch, io.Discard); err != nil {
		t.Fatal(err)
	}
}

func source() map[string]string {
	a := map[string]string{"kaetzli-linux-x86_64": "ELF", "kaetzli-darwin-arm64": "Mach-O", "uki-amd64.pcr.json": "{}"}
	for k, v := range assets {
		a[k] = v
	}
	return withSums(a)
}

func TestAMirrorIsReadAsAFileURLAndOverPlainHTTP(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a mirror")
	mirrored(t, dir, name, "amd64", source())
	srv := httptest.NewServer(http.FileServer(http.Dir(dir)))
	defer srv.Close()
	for _, base := range []string{"file://" + dir, srv.URL} {
		c := New(base)
		if got, err := c.Latest(); err != nil || got != name {
			t.Fatalf("%s: Latest() = %q, %v", base, got, err)
		}
		c.Attest = nil
		got, err := c.Fetch(t.TempDir(), name, "amd64", io.Discard)
		if err != nil {
			t.Fatalf("%s: %v", base, err)
		}
		if b, err := os.ReadFile(filepath.Join(got, "extensions/podman.raw")); err != nil || string(b) != "podman" {
			t.Errorf("%s: podman.raw = %q, %v", base, b, err)
		}
	}
}

// The launcher comes along: one too old for a new snapshot's signature is replaced by the
// same path. What a boot does not need and the disk images do not.
func TestAMirrorHoldsWhatOneArchBootsAndTheLaunchers(t *testing.T) {
	dir := t.TempDir()
	mirrored(t, dir, name, "amd64", source())
	at := filepath.Join(dir, "download", name)
	for _, f := range []string{"SHA256SUMS", "SHA256SUMS.sigstore.json", "rootfs-amd64.erofs", "kaetzli-linux-x86_64", "kaetzli-darwin-arm64"} {
		if _, err := os.Stat(filepath.Join(at, f)); err != nil {
			t.Error(err)
		}
	}
	for _, f := range []string{"rootfs-arm64.erofs", "sbom-amd64.json"} {
		if _, err := os.Stat(filepath.Join(at, f)); err == nil {
			t.Errorf("%s was mirrored", f)
		}
	}
	mirrored(t, dir, name, "arm64", source())
	for _, f := range []string{"rootfs-amd64.erofs", "rootfs-arm64.erofs"} {
		if _, err := os.Stat(filepath.Join(at, f)); err != nil {
			t.Errorf("after mirroring the other arch too: %v", err)
		}
	}
}

func TestMirroringAnOlderSnapshotLeavesLatestAtTheNewest(t *testing.T) {
	dir := t.TempDir()
	mirrored(t, dir, name, "amd64", source())
	mirrored(t, dir, older, "amd64", source())
	if got, err := New("file://" + dir).Latest(); err != nil || got != name {
		t.Fatalf("Latest() = %q, %v", got, err)
	}
}

func TestMirrorReplacesAFileThatDoesNotMatch(t *testing.T) {
	dir := t.TempDir()
	mirrored(t, dir, name, "amd64", source())
	bad := filepath.Join(dir, "download", name, "kernel-amd64")
	if err := os.WriteFile(bad, []byte("cut sho"), 0o644); err != nil {
		t.Fatal(err)
	}
	mirrored(t, dir, name, "amd64", source())
	if b, _ := os.ReadFile(bad); string(b) != "kernel amd64" {
		t.Fatalf("kernel-amd64 = %q", b)
	}
}

func TestMirrorWritesNothingItCouldNotVerify(t *testing.T) {
	tampered := source()
	tampered["kernel-amd64"] = "kernel AMD64"
	for _, tc := range []struct {
		want   string
		files  map[string]string
		attest func(string, []byte) (json.RawMessage, error)
	}{
		{"no attestation verifies", source(), func(string, []byte) (json.RawMessage, error) { return nil, errors.New("no attestation verifies") }},
		{"attestation", source(), nil},
		{"checksum mismatch: kernel-amd64", tampered, signed},
	} {
		dir := t.TempDir()
		c := New(serve(t, name, tc.files, "").URL)
		c.Attest = tc.attest
		if err := c.Mirror(dir, name, "amd64", io.Discard); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("err = %v, want %q", err, tc.want)
		}
		if _, err := os.Stat(filepath.Join(dir, "latest")); err == nil {
			t.Errorf("%s: the mirror offers it all the same", tc.want)
		}
		if _, err := os.Stat(filepath.Join(dir, "download", name, "SHA256SUMS")); err == nil {
			t.Errorf("%s: SHA256SUMS was written", tc.want)
		}
	}
}

// testdata/SHA256SUMS is a published snapshot's, and the bundle is GitHub's for it
// (internal/attest/testdata).
func real(t *testing.T) (sums []byte, bundle json.RawMessage) {
	t.Helper()
	sums, err := os.ReadFile("testdata/SHA256SUMS")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../attest/testdata/attestations.json")
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Attestations []struct {
			Bundle json.RawMessage `json:"bundle"`
		} `json:"attestations"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return sums, out.Attestations[0].Bundle
}

func TestASavedBundleIsVerifiedWithoutTheNetwork(t *testing.T) {
	sums, bundle := real(t)
	other := append([]byte(strings.Repeat("0", 64)+"  extra\n"), sums...)
	for _, tc := range []struct {
		what, want string
		sums       []byte
		bundle     string
	}{
		{"the snapshot's own", "", sums, string(bundle)},
		{"for other bytes", "no subject has sha256", other, string(bundle)},
		{"no bundle", "SHA256SUMS.sigstore.json", sums, ""},
		{"not a bundle", "not a bundle", sums, "<html>"},
	} {
		dir := t.TempDir()
		at := filepath.Join(dir, "download", name)
		if err := os.MkdirAll(at, 0o755); err != nil {
			t.Fatal(err)
		}
		if tc.bundle != "" {
			if err := os.WriteFile(filepath.Join(at, "SHA256SUMS.sigstore.json"), []byte(tc.bundle), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		_, err := New("file://"+dir).Attest(name, tc.sums)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: %v, want %q", tc.what, err, tc.want)
		}
	}
}

func TestAMirrorWithoutLatestSaysSo(t *testing.T) {
	if got, err := New("file://" + t.TempDir()).Latest(); err == nil {
		t.Fatalf("Latest() = %q", got)
	}
}

// A server cannot send the launcher to a file of this host.
func TestARedirectToAFileIsNotFollowed(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(secret, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.RedirectHandler("file://"+secret, http.StatusFound))
	defer srv.Close()
	if err := New(srv.URL).get(srv.URL+"/x", io.Discard); err == nil {
		t.Fatal("followed")
	}
}
