package site

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPHPLaravelFeatureProviderPreservesPackageAndStrategyRules(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "current"), 0755); err != nil {
		t.Fatal(err)
	}
	lock := []byte(`{"packages":[{"name":"laravel/framework","version":"v12.2.0"},{"name":"laravel/horizon","version":"v5.1.0"},{"name":"laravel/nightwatch","version":"v1.2.0"},{"name":"laravel/octane","version":"v2.0.0"}]}`)
	for _, dir := range []string{root, filepath.Join(root, "current")} {
		if err := os.WriteFile(filepath.Join(dir, "composer.lock"), lock, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, appType := range []string{"laravel", "php"} {
		for _, strategy := range []string{"standard", "zero-downtime"} {
			t.Run(appType+"/"+strategy, func(t *testing.T) {
				got, err := DetectLaravelFeatures(root, appType, strategy)
				if err != nil || !got.Detected || !got.DependencyFileFound || got.Version != "v12.2.0" {
					t.Fatalf("framework detection changed: %+v %v", got, err)
				}
				for _, support := range []LaravelFeatureSupport{got.Scheduler, got.QueueWorker, got.Maintenance} {
					if !support.Installed || !support.Available {
						t.Fatalf("missing core support: %+v", support)
					}
				}
				if !got.Horizon.Available || got.Horizon.Version != "v5.1.0" || !got.Nightwatch.Available || got.Nightwatch.Version != "v1.2.0" {
					t.Fatalf("optional package detection changed: %+v", got)
				}
				if !got.Octane.Installed || got.Octane.Version != "v2.0.0" || got.Octane.Available != (strategy != "zero-downtime") {
					t.Fatalf("Octane installed and available must remain distinct: %+v", got.Octane)
				}
			})
		}
	}
	// A stale root lock must not grant packages to a different active release.
	if err := os.WriteFile(filepath.Join(root, "current", "composer.lock"), []byte(`{"packages":[{"name":"laravel/framework","version":"v13.0.0"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := DetectLaravelFeatures(root, "laravel", "zero-downtime")
	if err != nil || got.Version != "v13.0.0" || got.Horizon.Installed || got.Nightwatch.Installed || got.Octane.Installed {
		t.Fatalf("inactive packages leaked into active release: %+v %v", got, err)
	}
}

func TestLaravelFeatureProviderDoesNotGrantPHPToOtherLanguages(t *testing.T) {
	root := t.TempDir()
	// No PHP parsing should happen for these types, even with an invalid lock.
	if err := os.WriteFile(filepath.Join(root, "composer.lock"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, appType := range []string{"node", "python", "wordpress", "html", "laravel-go", "laravel-rust", "unknown", ""} {
		got, err := DetectLaravelFeatures(root, appType, "standard")
		if err != nil || got != (LaravelFeatureCapabilities{}) {
			t.Fatalf("%q admitted PHP features: %+v %v", appType, got, err)
		}
	}
	if _, err := DetectLaravelFeatures(root, "laravel", "standard"); err == nil {
		t.Fatal("unreadable PHP capabilities must retain an error")
	}
	if err := os.Remove(filepath.Join(root, "composer.lock")); err != nil {
		t.Fatal(err)
	}
	got, err := DetectLaravelFeatures(root, "php", "standard")
	if err != nil || got != (LaravelFeatureCapabilities{}) {
		t.Fatalf("missing lock must not invent a Laravel installation: %+v %v", got, err)
	}
}
