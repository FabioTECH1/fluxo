package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallerUnpublishedLoaderNeverCompletesFromZeroJobs(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(map[bool]string{false: "zero-jobs", true: "enabled-job"}[enabled], func(t *testing.T) {
			_, j, entry := loaderStoreFixture()
			j.LoaderEpochEstablished = false
			j.Entries = map[int]Entry{}
			if enabled {
				j.Entries[entry.ID] = entry
			}
			s := emptyLoaderStore()
			beforeJournal, _ := json.Marshal(j)
			beforeStore, _ := json.Marshal(s)
			calls := 0
			ready, err := installerLoaderProviderReady(context.Background(), j, s, func(_ context.Context, saved *LoaderProvider) (LoaderProvider, error) {
				calls++
				if saved != nil {
					t.Fatal("first qualification inherited a nonexistent saved provider")
				}
				return LoaderProvider{}, nil
			})
			if err != nil || ready || calls != 1 {
				t.Fatalf("unpublished loader completed: ready=%v calls=%d err=%v", ready, calls, err)
			}
			afterJournal, _ := json.Marshal(j)
			afterStore, _ := json.Marshal(s)
			if string(beforeJournal) != string(afterJournal) || string(beforeStore) != string(afterStore) {
				t.Fatal("readiness check manufactured initial publication evidence")
			}
		})
	}
}

func TestInstallerUnpublishedLoaderSurfacesQualificationFailure(t *testing.T) {
	_, j, _ := loaderStoreFixture()
	j.LoaderEpochEstablished = false
	j.Entries = map[int]Entry{}
	for _, cause := range []error{
		errors.New("reviewed systemd lookup dependency version differs: systemd"),
		diagnostic("backend_inactive", "The scheduling service is not running."),
		context.DeadlineExceeded,
	} {
		ready, err := installerLoaderProviderReady(context.Background(), j, emptyLoaderStore(), func(context.Context, *LoaderProvider) (LoaderProvider, error) {
			return LoaderProvider{}, cause
		})
		if ready || !errors.Is(err, cause) {
			t.Fatalf("unpublished provider hid its actual refusal: ready=%v err=%v want=%v", ready, err, cause)
		}
	}
}

func TestInstallerLoaderReadinessRefusesMissingOrConflictingHistory(t *testing.T) {
	for _, state := range []string{"historical-schema", "missing-current", "pending-publication", "unpublished-current", "marker-store-disagree"} {
		t.Run(state, func(t *testing.T) {
			s, j, _ := loaderStoreFixture()
			s = loaderFixturePublished(s)
			j.LoaderEpochEstablished = true
			switch state {
			case "historical-schema":
				j.Schema = 4
			case "missing-current":
				s = emptyLoaderStore()
			case "pending-publication":
				s.Pending = "retained-exact-pending-operation"
			case "unpublished-current":
				epoch := s.Epochs[s.Current]
				epoch.Phase = "prepared"
				s.Epochs[s.Current] = epoch
			case "marker-store-disagree":
				j.LoaderEpochEstablished = false
			}
			ready, err := installerLoaderProviderReady(context.Background(), j, s, func(context.Context, *LoaderProvider) (LoaderProvider, error) {
				t.Fatal("inconsistent loader history reached current qualification")
				return LoaderProvider{}, nil
			})
			if ready || err == nil {
				t.Fatalf("unconfirmed history passed readiness: ready=%v err=%v", ready, err)
			}
		})
	}
}

func TestInstallerPublishedLoaderStillRequiresItsExactProvider(t *testing.T) {
	for _, state := range []string{"exact", "runtime-changed", "policy-refused", "empty-target-epoch"} {
		t.Run(state, func(t *testing.T) {
			s, j, _ := loaderStoreFixture()
			s = loaderFixturePublished(s)
			j.LoaderEpochEstablished = true
			if state == "empty-target-epoch" {
				j.Entries = map[int]Entry{}
				epoch := s.Epochs[s.Current]
				epoch.Targets = map[int]LoaderTarget{}
				s.Epochs[s.Current] = epoch
			}
			want := s.Epochs[s.Current].Provider
			calls := 0
			ready, err := installerLoaderProviderReady(context.Background(), j, s, func(_ context.Context, saved *LoaderProvider) (LoaderProvider, error) {
				calls++
				if saved == nil || !sameLoaderProvider(*saved, want) {
					t.Fatal("readiness lost the saved provider selector")
				}
				current := *saved
				if state == "runtime-changed" {
					current.RuntimeHash = strings.Repeat("f", 64)
				} else if state == "policy-refused" {
					return LoaderProvider{}, ErrLoaderPolicyChanged
				}
				return current, nil
			})
			if calls != 1 {
				t.Fatal("provider observation was skipped", calls)
			}
			if state == "exact" || state == "empty-target-epoch" {
				if !ready || err != nil {
					t.Fatal("actual published provider refused", ready, err)
				}
			} else if ready || state == "policy-refused" && !errors.Is(err, ErrLoaderPolicyChanged) {
				t.Fatal("changed provider passed readiness or lost its cause", ready, err)
			}
		})
	}
}

func TestInstallerAbsentLoaderWaitDoesNotInitializeSubsystem(t *testing.T) {
	old := stateDir
	stateDir = filepath.Join(t.TempDir(), "absent-scheduler")
	t.Cleanup(func() { stateDir = old })
	if err := WaitInstallerLoaderAcknowledgements(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{stateDir, stateDir + ".initialized"} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("absent subsystem was initialized by a readiness wait", path, err)
		}
	}
}
