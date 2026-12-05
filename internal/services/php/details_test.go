package php

import (
	"context"
	"reflect"
	"testing"
)

func TestExtensionInventoryOnlyUsesInstalledBranchPackages(t *testing.T) {
	input := "php8.4-fpm\tinstalled\nphp8.4-curl\tinstalled\nphp8.3-mysql\tinstalled\nphp8.4-redis\tconfig-files\nphp8.4-zip\tunpacked\nphp8.4-curl\tinstalled\n--root=/tmp\tinstalled\nphp8.4-../secret\tinstalled\n"
	if got := installedBranchPackages(input, "8.4"); !reflect.DeepEqual(got, []string{"php8.4-fpm", "php8.4-curl"}) {
		t.Fatalf("unexpected package selection: %v", got)
	}
	for _, version := range []string{"../8.4", "8.4.26", "8.4;id", "--help", "8.444", ""} {
		if _, err := InstalledExtensions(context.Background(), version); err == nil {
			t.Fatalf("invalid branch accepted: %q", version)
		}
	}
}

func TestExtensionNamesAreSortedMinimalAndExcludeConfigPaths(t *testing.T) {
	files := `/usr/share/php8.4-mysql/mysql/pdo_mysql.ini
/usr/share/php8.4-curl/curl/curl.ini
/usr/share/php8.4-common/common/pdo.ini
/usr/share/php8.4-curl/curl/curl.ini
/usr/share/php8.3-redis/redis/redis.ini
/etc/php/8.4/fpm/php.ini
/usr/share/php8.4-dev/../../secrets.ini
/usr/share/php8.4-mysql/mysql/<script>.ini
/usr/share/php8.4-common/common/pdo.so
`
	if got := extensionNames(files, "8.4"); !reflect.DeepEqual(got, []string{"curl", "pdo", "pdo_mysql"}) {
		t.Fatalf("unexpected module names: %v", got)
	}
	if got := extensionNames("", "8.4"); got == nil || len(got) != 0 {
		t.Fatal("empty inventory must be an empty array")
	}
}
