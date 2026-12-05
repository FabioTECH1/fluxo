package site

import "fluxo/internal/services/laravelgo"

// LaravelFeatureSupport separates installed packages from whether a feature
// can be enabled for this site's deployment strategy. Enabled processes are
// observed independently by the server so missing packages remain removable.
type LaravelFeatureSupport struct {
	Installed bool
	Available bool
	Version   string
}

type LaravelFeatureCapabilities struct {
	DependencyFileFound bool
	Detected            bool
	Version             string
	Scheduler           LaravelFeatureSupport
	QueueWorker         LaravelFeatureSupport
	Maintenance         LaravelFeatureSupport
	Nightwatch          LaravelFeatureSupport
	Horizon             LaravelFeatureSupport
	Octane              LaravelFeatureSupport
}

// DetectLaravelFeatures dispatches only to implemented language providers.
// A PHP-looking lockfile cannot grant PHP features to another application type.
func DetectLaravelFeatures(sitePath, appType, deploymentStrategy string) (LaravelFeatureCapabilities, error) {
	switch appType {
	case laravelgo.AppType:
		return detectGoLaravelFeatures(sitePath, deploymentStrategy)
	case "laravel", "php":
		return detectPHPLaravelFeatures(sitePath, deploymentStrategy)
	default:
		return LaravelFeatureCapabilities{}, nil
	}
}

func detectPHPLaravelFeatures(sitePath, deploymentStrategy string) (LaravelFeatureCapabilities, error) {
	packages, err := DetectComposerCapabilities(sitePath, deploymentStrategy)
	if err != nil {
		return LaravelFeatureCapabilities{}, err
	}
	core := LaravelFeatureSupport{Installed: packages.Laravel, Available: packages.Laravel, Version: packages.LaravelVersion}
	return LaravelFeatureCapabilities{
		DependencyFileFound: packages.LockFound,
		Detected:            packages.Laravel,
		Version:             packages.LaravelVersion,
		Scheduler:           core,
		QueueWorker:         core,
		Maintenance:         core,
		Nightwatch: LaravelFeatureSupport{
			Installed: packages.Nightwatch, Available: packages.Nightwatch, Version: packages.NightwatchVersion,
		},
		Horizon: LaravelFeatureSupport{
			Installed: packages.Horizon, Available: packages.Horizon, Version: packages.HorizonVersion,
		},
		Octane: LaravelFeatureSupport{
			Installed: packages.Octane, Available: packages.Octane && deploymentStrategy != "zero-downtime", Version: packages.OctaneVersion,
		},
	}, nil
}

func detectGoLaravelFeatures(sitePath, strategy string) (LaravelFeatureCapabilities, error) {
	if strategy != "standard" {
		return LaravelFeatureCapabilities{}, nil
	}
	capabilities, err := laravelgo.DetectCapabilities(laravelgo.RuntimePath(sitePath))
	feature := func(installed bool) LaravelFeatureSupport {
		return LaravelFeatureSupport{Installed: installed, Available: installed && laravelgo.Enabled(), Version: capabilities.Version}
	}
	return LaravelFeatureCapabilities{
		Detected: capabilities.Detected, Version: capabilities.Version,
		Maintenance: feature(capabilities.Maintenance),
		QueueWorker: feature(capabilities.QueueWorker),
		Scheduler:   feature(capabilities.Scheduler),
	}, err
}
