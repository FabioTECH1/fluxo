package gotoolchain

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMetadataRequiresExactStableCompatibleAsset(t *testing.T) {
	known, err := BootstrapRelease()
	if err != nil {
		t.Fatal(err)
	}
	record := func(version string, stable bool, files ...Release) map[string]any {
		return map[string]any{"version": version, "stable": stable, "files": files}
	}
	decode := func(catalog ...map[string]any) ([]Release, error) {
		body, err := json.Marshal(catalog)
		if err != nil {
			t.Fatal(err)
		}
		return decodeMetadata(bytes.NewReader(body), known.Arch)
	}
	old := known
	old.Version = "go1.27.3"
	old.Filename = old.Version + ".linux-" + known.Arch + ".tar.gz"
	got, err := decode(record(old.Version, true, old), record("go1.28.0", true), record("go1.27.5rc1", false), record(known.Version, true, known))
	if err != nil || len(got) != 2 || got[0] != known || got[1] != old {
		t.Fatalf("unexpected supported catalog: %+v, %v", got, err)
	}
	if _, err := decode(record(known.Version, true, known, known)); err == nil {
		t.Fatal("accepted two candidates for the same patch")
	}
	for _, mutate := range []func(*Release){
		func(r *Release) { r.Filename = "another.tar.gz" },
		func(r *Release) { r.Version = "go1.27.3" },
		func(r *Release) { r.Size = maxArchive + 1 },
		func(r *Release) { r.SHA256 = strings.Repeat("x", 64) },
	} {
		item := known
		mutate(&item)
		if _, err := decode(record(known.Version, true, item)); err == nil {
			t.Fatalf("accepted invalid release %+v", item)
		}
	}
}

func TestArchiveChecksSizeAndDigestBeforeExpansion(t *testing.T) {
	exact := "official archive test data"
	sum := sha256.Sum256([]byte(exact))
	reviewed := Release{Size: int64(len(exact)), SHA256: hex.EncodeToString(sum[:])}
	for _, test := range []struct {
		body string
		ok   bool
	}{
		{exact, true}, {exact + "!", false}, {exact[:5], false}, {strings.ToUpper(exact), false},
	} {
		err := verifyDownload(io.Discard, strings.NewReader(test.body), reviewed)
		if (err == nil) != test.ok {
			t.Fatalf("unexpected verification for size %d: %v", len(test.body), err)
		}
	}
}

func archiveForTest(t *testing.T, headers ...tar.Header) []byte {
	t.Helper()
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	tw := tar.NewWriter(z)
	for _, h := range headers {
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(tw, io.LimitReader(strings.NewReader("content"), h.Size)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestExpansionAcceptsOnlyExpectedRegularFiles(t *testing.T) {
	binary := tar.Header{Name: "go/bin/go", Typeflag: tar.TypeReg, Mode: 04755, Size: 7}
	version := tar.Header{Name: "go/VERSION", Typeflag: tar.TypeReg, Mode: 0644, Size: 7}
	folder := t.TempDir()
	if err := expandArchive(context.Background(), folder, bytes.NewReader(archiveForTest(t, binary, version))); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(folder, "go/bin/go"))
	if err != nil || info.Mode().Perm() != 0755 || info.Mode()&os.ModeSetuid != 0 {
		t.Fatalf("unexpected executable mode: %v", err)
	}
	for _, unexpected := range []tar.Header{
		{Name: "other/file", Typeflag: tar.TypeReg},
		{Name: "go/bin/alias", Typeflag: tar.TypeSymlink, Linkname: "go"},
		binary,
	} {
		files := archiveForTest(t, binary, version, unexpected)
		if err := expandArchive(context.Background(), t.TempDir(), bytes.NewReader(files)); err == nil {
			t.Fatalf("accepted unexpected archive member: %q", unexpected.Name)
		}
	}
	if err := expandArchive(context.Background(), t.TempDir(), bytes.NewReader([]byte("invalid gzip"))); err == nil {
		t.Fatal("invalid compression was accepted")
	}
}
