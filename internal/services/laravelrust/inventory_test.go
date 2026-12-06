package laravelrust

import (
	"bytes"
	"crypto"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/openpgp"
	"golang.org/x/crypto/openpgp/armor"
	"golang.org/x/crypto/openpgp/packet"
)

func TestRustMountBoundariesRejectSameDeviceNestedMounts(t *testing.T) {
	const directory = "/opt/fluxo/rust/1.100.1"
	for _, target := range []string{directory, directory + "/lib", directory + `/path\040with\040spaces`} {
		mounts := []byte("31 22 8:1 / / rw - ext4 /dev/test rw\n32 31 8:1 /another " + target + " rw - ext4 /dev/test rw\n")
		if err := checkMounts(directory, mounts); err == nil {
			t.Fatalf("accepted mount at %s", target)
		}
	}
	if err := checkMounts(directory, []byte("31 22 8:1 / / rw - ext4 /dev/test rw\n32 31 8:1 /a "+directory+"0 rw - ext4 /dev/test rw\n")); err != nil {
		t.Fatal(err)
	}
}

func TestRustInventoryDetectsDamagedOrAddedPayload(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"bin/rustc", "bin/cargo", "lib/rustlib/test/lib/libcore-aaa.rlib", "lib/rustlib/test/lib/libstd-bbb.rlib"} {
		assetFile(t, root, path, "first")
	}
	before, err := managedPayload(root, uint32(os.Geteuid()), false)
	if err != nil {
		t.Fatal(err)
	}
	assetFile(t, root, "lib/rustlib/test/lib/libcore-aaa.rlib", "other")
	after, err := managedPayload(root, uint32(os.Geteuid()), false)
	if err != nil || slices.Equal(before, after) {
		t.Fatal("same-size payload change left receipt unchanged")
	}
	if err := os.Remove(filepath.Join(root, "lib/rustlib/test/lib/libcore-aaa.rlib")); err != nil {
		t.Fatal(err)
	}
	missing, err := managedPayload(root, uint32(os.Geteuid()), false)
	if err != nil || len(missing) != len(before)-1 {
		t.Fatal("missing native library did not change inventory")
	}
	if err := os.Mkdir(filepath.Join(root, "additional"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := managedPayload(root, uint32(os.Geteuid()), false); err == nil {
		t.Fatal("unknown directory accepted")
	}
}

func TestRustReleaseSignatureTimeAndRevocation(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	created := now.Add(-time.Hour)
	config := &packet.Config{Time: func() time.Time { return created }, DefaultHash: crypto.SHA256}
	entity, err := openpgp.NewEntity("Fixture", "", "fixture@example.test", config)
	if err != nil {
		t.Fatal(err)
	}
	data := "signed local test fixture"
	sign := func(at time.Time, lifetime *uint32) []byte {
		t.Helper()
		sig := &packet.Signature{SigType: packet.SigTypeBinary, PubKeyAlgo: entity.PrimaryKey.PubKeyAlgo, Hash: crypto.SHA256,
			CreationTime: at, IssuerKeyId: &entity.PrimaryKey.KeyId, SigLifetimeSecs: lifetime}
		hash := crypto.SHA256.New()
		_, _ = hash.Write([]byte(data))
		if err := sig.Sign(hash, entity.PrivateKey, config); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		writer, err := armor.Encode(&out, "PGP SIGNATURE", nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := sig.Serialize(writer); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	keys := openpgp.EntityList{entity}
	verify := func(signature []byte) error {
		return verifyReleaseSignature(keys, strings.NewReader(data), signature, now)
	}
	good := sign(now.Add(-time.Minute), nil)
	if err := verify(good); err != nil {
		t.Fatal(err)
	}
	if err := verify(sign(now.Add(time.Minute), nil)); err == nil {
		t.Fatal("future signature accepted")
	}
	lifetime := uint32(30)
	if err := verify(sign(now.Add(-time.Minute), &lifetime)); err == nil {
		t.Fatal("expired signature accepted")
	}
	for _, identity := range entity.Identities {
		identity.SelfSignature.KeyLifetimeSecs = &lifetime
	}
	if err := verify(good); err == nil {
		t.Fatal("expired signer accepted")
	}
	for _, identity := range entity.Identities {
		identity.SelfSignature.KeyLifetimeSecs = nil
	}
	entity.Revocations = []*packet.Signature{{SigType: packet.SigTypeKeyRevocation}}
	if err := verify(good); err == nil {
		t.Fatal("revoked signer accepted")
	}
}
