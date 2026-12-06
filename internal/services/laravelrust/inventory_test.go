package laravelrust

import (
	"bytes"
	"context"
	"crypto"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	_ "modernc.org/sqlite"

	"golang.org/x/crypto/openpgp"
	"golang.org/x/crypto/openpgp/armor"
	"golang.org/x/crypto/openpgp/packet"
)

func TestRustProbeDescriptorCapabilityPolicy(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "compiler")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	for _, status := range []error{unix.ENODATA, unix.EACCES, unix.ENOTSUP, nil} {
		err := rejectFileCapabilities(file, func(fd int, name string, buffer []byte) (int, error) {
			if fd != int(file.Fd()) || name != "security.capability" || buffer != nil {
				t.Fatal("capabilities were not checked on the payload descriptor")
			}
			return 0, status
		})
		if (err == nil) != (status == unix.ENODATA) {
			t.Fatalf("capability result %v produced %v", status, err)
		}
	}
}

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
	before, err := managedPayload(t.Context(), root, uint32(os.Geteuid()), false)
	if err != nil {
		t.Fatal(err)
	}
	assetFile(t, root, "lib/rustlib/test/lib/libcore-aaa.rlib", "other")
	after, err := managedPayload(t.Context(), root, uint32(os.Geteuid()), false)
	if err != nil || slices.Equal(before, after) {
		t.Fatal("same-size payload change left receipt unchanged")
	}
	if err := os.Remove(filepath.Join(root, "lib/rustlib/test/lib/libcore-aaa.rlib")); err != nil {
		t.Fatal(err)
	}
	missing, err := managedPayload(t.Context(), root, uint32(os.Geteuid()), false)
	if err != nil || len(missing) != len(before)-1 {
		t.Fatal("missing native library did not change inventory")
	}
	if err := os.Mkdir(filepath.Join(root, "additional"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := managedPayload(t.Context(), root, uint32(os.Geteuid()), false); err == nil {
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
	if err := verify(append(append([]byte(nil), good...), good...)); err == nil {
		t.Fatal("extra armored signature was accepted")
	}
	for _, alteration := range [][]byte{
		bytes.Replace(good, []byte("-----END PGP SIGNATURE-----"), []byte("-----END OTHER FOOTER-----\n-----END PGP SIGNATURE-----"), 1),
		append(append([]byte(nil), good...), []byte(" \n")...),
		append([]byte(" "), good...),
	} {
		if err := verify(alteration); err == nil {
			t.Fatal("malformed OpenPGP envelope was accepted")
		}
	}
	block, err := armor.Decode(bytes.NewReader(good))
	if err != nil {
		t.Fatal(err)
	}
	packetBytes, err := io.ReadAll(block.Body)
	if err != nil {
		t.Fatal(err)
	}
	// Reframe the valid packet with one extra byte inside the declared
	// body. The pinned parser reads ahead across the unused byte.
	body := packetBytes[1:]
	switch {
	case body[0] < 192:
		body = body[1:]
	case body[0] < 224:
		body = body[2:]
	case body[0] == 255:
		body = body[5:]
	default:
		t.Fatal("unexpected fixture packet header")
	}
	padded := []byte{0xc2, 255, 0, 0, byte((len(body) + 1) >> 8), byte(len(body) + 1)}
	padded = append(padded, body...)
	padded = append(padded, 0)
	if err := verifySignaturePacket(keys, strings.NewReader(data), padded, now); err == nil {
		t.Fatal("unused byte inside an otherwise valid OpenPGP signature packet was accepted")
	}
	var extended bytes.Buffer
	writer, err := armor.Encode(&extended, "PGP SIGNATURE", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(append(packetBytes, 0xff, 0x01, 0x00)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := verify(extended.Bytes()); err == nil {
		t.Fatal("extra unknown OpenPGP packet was accepted")
	}
	subkey := entity.Subkeys[0]
	subkey.Sig.CreationTime = now.Add(-30 * time.Second)
	signer := openpgp.Key{Entity: entity, PublicKey: subkey.PublicKey, SelfSignature: subkey.Sig}
	if validSigningKey(signer, now, now.Add(-time.Minute)) {
		t.Fatal("data signed before subkey binding was accepted")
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

func TestManagedRustInventoryRejectsSpecialMode(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0755); err != nil {
		t.Fatal(err)
	}
	assetFile(t, root, "bin/rustc", "inert compiler bytes")
	assetFile(t, root, "libexec/cc-wrapper", "inert helper bytes")
	assetFile(t, root, "fluxo-release.json", "{}")
	for _, target := range []string{"bin/rustc", "libexec/cc-wrapper", "fluxo-release.json", "bin"} {
		t.Run(target, func(t *testing.T) {
			path := filepath.Join(root, target)
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			base := info.Mode().Perm()
			if _, err := managedPayload(t.Context(), root, uint32(os.Geteuid()), false); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := os.Chmod(path, base); err != nil {
					t.Error(err)
				}
			}()
			for _, mode := range []os.FileMode{os.ModeSetuid, os.ModeSetgid, os.ModeSticky} {
				if err := os.Chmod(path, base|mode); err != nil {
					t.Fatal(err)
				}
				info, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				if info.Mode()&mode == 0 || info.Mode().Perm() != base {
					t.Fatalf("fixture did not retain requested mode: %v", info.Mode())
				}
				if _, err := managedPayload(t.Context(), root, uint32(os.Geteuid()), false); err == nil {
					t.Errorf("managed inventory accepted %v on %s", mode, target)
				}
			}
		})
	}
}

func TestRetiredRustInventorySurvivesUnknownContentsAndPartialCleanup(t *testing.T) {
	parent := t.TempDir()
	retired := filepath.Join(parent, "retired")
	assetFile(t, retired, "bin/rustc", "approved compiler bytes")
	assetFile(t, retired, "fluxo-release.json", "approved receipt")
	dir, err := openDirectory(retired)
	if err != nil {
		t.Fatal(err)
	}
	meta, err := dir.Stat()
	if err != nil {
		t.Fatal(err)
	}
	st := meta.Sys().(*syscall.Stat_t)
	uid := uint32(os.Geteuid())
	entries, err := retirementEntries(t.Context(), dir, uid)
	dir.Close()
	if err != nil {
		t.Fatal(err)
	}
	approved := Retirement{Identity: Identity{Device: uint64(st.Dev), Inode: st.Ino}, Children: entries}
	remove := func(sync func(*os.File) error) error {
		return removeReviewedTree(t.Context(), parent, "retired", approved, uid, sync, func() error { return nil })
	}
	assetFile(t, retired, "operator.txt", "unreviewed")
	if err := remove((*os.File).Sync); err == nil {
		t.Fatal("cleanup consumed an unknown child")
	}
	for _, name := range []string{"bin/rustc", "fluxo-release.json", "operator.txt"} {
		if _, err := os.Stat(filepath.Join(retired, name)); err != nil {
			t.Fatalf("failed cleanup changed %s: %v", name, err)
		}
	}
	for _, name := range []string{"operator.txt", "fluxo-release.json"} {
		if err := os.Remove(filepath.Join(retired, name)); err != nil {
			t.Fatal(err)
		}
	}
	data := filepath.Join(retired, "bin/rustc")
	kept := filepath.Join(parent, "kept")
	if err := os.Rename(data, kept); err != nil {
		t.Fatal(err)
	}
	assetFile(t, retired, "bin/rustc", "approved compiler bytes")
	if err := remove((*os.File).Sync); err == nil {
		t.Fatal("cleanup trusted a same-content replacement")
	}
	if err := os.Rename(kept, data); err != nil {
		t.Fatal(err)
	}
	syncFailure := errors.New("injected parent fsync failure")
	if err := remove(func(*os.File) error { return syncFailure }); !errors.Is(err, syncFailure) {
		t.Fatalf("unsynced absence reported as success: %v", err)
	}
	retried := false
	if err := remove(func(f *os.File) error { retried = true; return f.Sync() }); err != nil || !retried {
		t.Fatalf("did not durably recheck absence: %v", err)
	}
}

func TestManagedRustInventoryObservesCancellation(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0755); err != nil {
		t.Fatal(err)
	}
	assetFile(t, root, "bin/rustc", "inert payload")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := managedPayload(ctx, root, uint32(os.Geteuid()), false); !errors.Is(err, context.Canceled) {
		t.Fatalf("inventory ignored cancellation: %v", err)
	}
}

func TestRustStatusDoesNotResolveEveryFailedHistoryPath(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE sites(id INTEGER,domain TEXT,path TEXT,app_type TEXT);
	   CREATE TABLE deployments(id INTEGER PRIMARY KEY,site_id INTEGER,status TEXT);
	   CREATE TABLE rust_deployment_compilers(deployment_id INTEGER PRIMARY KEY,version TEXT,artifact_sha256 TEXT,framework_version TEXT);
	   INSERT INTO sites(id,domain,path,app_type) VALUES(1,'rust-status.test','/home/fluxo/rust-status.test','laravel-rust');
	   INSERT INTO deployments(id,site_id,status) SELECT x, 1, 'failed' FROM (
	     WITH RECURSIVE series(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM series WHERE x<12000)
	     SELECT x FROM series
	   );
	   INSERT INTO rust_deployment_compilers(deployment_id,version,artifact_sha256,framework_version)
	   SELECT id,'1.100.1','retained','0.2.0' FROM deployments;`); err != nil {
		t.Fatal(err)
	}
	refs, err := activeFailedReferences(t.Context(), db, map[string]bool{"1.100.0": true})
	if err != nil || len(refs) != 1 || !refs["1.100.0"] || refs["1.100.1"] {
		t.Fatalf("failed-only history changed live compiler references: %v %v", refs, err)
	}
}

func TestRustStatusExactSQLUsesPublishedSchemaIndexAcrossFailedHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "published.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	published, err := os.ReadFile("../../database/testdata/published-v0.4.61-schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	rustSchemaFile, err := os.ReadFile("../../database/rust_toolchain.go")
	if err != nil {
		t.Fatal(err)
	}
	_, extension, ok := strings.Cut(string(rustSchemaFile), "const RustToolchainSchema = `")
	rustSchema, _, complete := strings.Cut(extension, "`")
	if !ok || !complete {
		t.Fatal("canonical Rust schema extension could not be read")
	}
	if _, err := db.Exec(string(published) + rustSchema); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sites(id,domain,path,app_type) VALUES(700,'rust-status.test','/home/fluxo/rust-status.test','laravel-rust');
		INSERT INTO deployments(id,site_id,status) VALUES(1,700,'success'),(2,700,'running');
		INSERT INTO rust_deployment_compilers(deployment_id,version,artifact_sha256,framework_version)
			VALUES(1,'1.99.1','success','0.2.0'),(2,'1.99.2','running','0.2.0');`); err != nil {
		t.Fatal(err)
	}
	start := 3
	for _, count := range []int{120, 12000, 120000} {
		if _, err := db.Exec(`WITH RECURSIVE series(id) AS (SELECT ? UNION ALL SELECT id+1 FROM series WHERE id < ?)
			INSERT INTO deployments(id,site_id,status) SELECT id,700,'failed' FROM series`, start, count+2); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO rust_deployment_compilers(deployment_id,version,artifact_sha256,framework_version)
			SELECT id,'1.99.3','failed','0.2.0' FROM deployments WHERE id >= ?`, start); err != nil {
			t.Fatal(err)
		}
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			rows, err := db.Query("EXPLAIN QUERY PLAN " + statusReferenceSQL)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var plan strings.Builder
			for rows.Next() {
				var id, parent, unused int
				var detail string
				if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
					t.Fatal(err)
				}
				plan.WriteString(detail + "\n")
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(plan.String(), "SCAN d USING INDEX idx_rust_retained_deployments") && !strings.Contains(plan.String(), "SCAN d USING COVERING INDEX idx_rust_retained_deployments") {
				t.Fatalf("production reference query scans outside the retained index:\n%s", plan.String())
			}
			// SQL coverage must not depend on the runner's /opt permissions or
			// compiler installation. Production supplies the verified bootstrap.
			refs, err := statusReferences(t.Context(), db, "1.99.0")
			if err != nil || !refs["1.99.0"] || !refs["1.99.1"] || !refs["1.99.2"] || refs["1.99.3"] {
				t.Fatalf("references with %d failed records = %v, %v", count, refs, err)
			}
		})
		start = count + 3
	}
}
