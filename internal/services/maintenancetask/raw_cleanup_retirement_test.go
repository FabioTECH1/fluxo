package maintenancetask

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRawCleanupRetirementBindsGeneratedPredecessorAndBoot(t *testing.T) {
	c, ok := Qualify(42, 0, "0 0 * * 0", PackageCleanupCommand, "root")
	if !ok {
		t.Fatal("invalid cleanup fixture")
	}
	raw := LegacyContent(c)
	if got, ok := generatedRawCleanup(42, raw); !ok || got != c {
		t.Fatal("did not identify the exact generated trigger")
	}
	for _, bad := range []string{
		strings.Replace(raw, "42", "43", 1), strings.Replace(raw, " root ", " fluxo ", 1),
		strings.Replace(raw, PackageCleanupCommand, "echo cleanup", 1), raw + "# changed\n",
	} {
		if _, ok := generatedRawCleanup(42, bad); ok {
			t.Errorf("nonmatching trigger was identified as generated cleanup: %q", bad)
		}
	}
	const previousBoot = "fd659a8a-9f90-4efd-8c53-a86ff065bf11"
	const currentBoot = "02ad5583-a983-4e35-a79e-ed383a007e36"
	record := rawCleanupRetirement{Boot: previousBoot, Contract: c, SHA256: digest([]byte(raw))}
	encode := func(record rawCleanupRetirement) []byte {
		t.Helper()
		b, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	loaded, err := decodeRawCleanupRetirement(encode(record))
	if err != nil {
		t.Fatal(err)
	}
	for _, boot := range []string{previousBoot, "", "unknown"} {
		if err := verifyRawCleanupRetirement(loaded, boot); err == nil {
			t.Errorf("accepted without verified intervening boot: %q", boot)
		}
	}
	if err := verifyRawCleanupRetirement(loaded, currentBoot); err != nil {
		t.Fatalf("different qualified boot refused: %v", err)
	}
	if err := verifyRawCleanupRetirement(nil, currentBoot); err != nil {
		t.Fatalf("genuine absence refused: %v", err)
	}
	for _, mutate := range []func(*rawCleanupRetirement){
		func(r *rawCleanupRetirement) { r.Contract.ID++ },
		func(r *rawCleanupRetirement) { r.Contract.Directory = "/tmp" },
		func(r *rawCleanupRetirement) { r.Boot = "" },
		func(r *rawCleanupRetirement) { r.SHA256 = strings.Repeat("0", 64) },
	} {
		corrupt := record
		mutate(&corrupt)
		if _, err := decodeRawCleanupRetirement(encode(corrupt)); err == nil {
			t.Error("accepted corrupt or mismatched predecessor evidence")
		}
	}
}
