package laravelrust

import (
	"strings"
	"testing"
)

func TestRustDotenvUsesFrameworkAssignmentsAtCapture(t *testing.T) {
	for _, fixture := range []struct {
		value, key, want string
	}{
		{"\ufeffDATABASE_URL=sqlite::memory:\n", "DATABASE_URL", "sqlite::memory:"},
		{"\ufeffexport INERTIA_SSR=true\n", "INERTIA_SSR", "true"},
		{"DATABASE_URL=(null)\nDATABASE_URL=postgres://db\n", "DATABASE_URL", ""},
		{"DATABASE_URL=\"(EMPTY)\"\n", "DATABASE_URL", ""},
		{"DRIVER=postgres\nDATABASE_URL=\"${DRIVER}://db/test\" # comment\n", "DATABASE_URL", "postgres://db/test"},
		{"OPT=yes\nINERTIA_SSR=$OPT\n", "INERTIA_SSR", "yes"},
		{"TITLE='literal ${MISSING}'\nOTHER=\"line\nnext\"\nDATABASE_URL=\n", "DATABASE_URL", ""},
		{"DB=postgres\nDB=mysql\nDATABASE_URL=${DB}://db\n", "DATABASE_URL", "mysql://db"},
	} {
		got, err := dotenvValue([]byte(fixture.value), fixture.key)
		if err != nil || got != fixture.want {
			t.Errorf("dotenv %q: got %q, %v, want %q", fixture.value, got, err, fixture.want)
		}
	}
	for _, value := range []string{"DATABASE_URL=${AMBIENT}\n", "DATABASE_URL=\nBROKEN='a secret"} {
		if _, err := dotenvValue([]byte(value), "DATABASE_URL"); err == nil || strings.Contains(err.Error(), "a secret") {
			t.Fatalf("unsafe resolution or disclosed value: %v", err)
		}
	}
}

func TestManagedDotenvInterpolationCannotBorrowProcessOverrides(t *testing.T) {
	for _, input := range []struct{ body, key string }{
		{"APP_BASE_PATH=sqlite\nDATABASE_URL=${APP_BASE_PATH}::memory:\n", "DATABASE_URL"},
		{"APP_BASE_PATH=sqlite\nDRIVER=${APP_BASE_PATH}\nDATABASE_URL=${DRIVER}::memory:\n", "DATABASE_URL"},
		{"FLUXO_MANAGED_LIFECYCLE=false\nINERTIA_SSR=${FLUXO_MANAGED_LIFECYCLE}\n", "INERTIA_SSR"},
		{"HOME=sqlite\nDATABASE_URL=${HOME}::memory:\n", "DATABASE_URL"},
	} {
		if _, err := dotenvValue([]byte(input.body), input.key); err == nil {
			t.Fatalf("accepted process-dependent %s", input.key)
		}
	}
	for _, input := range []struct{ body, key, want string }{
		{"APP_BASE_PATH=sqlite\nUNUSED=${APP_BASE_PATH}\nDATABASE_URL=sqlite::memory:\n", "DATABASE_URL", "sqlite::memory:"},
		{"WEB_DRIVER=sqlite\nALIAS=${WEB_DRIVER}\nDATABASE_URL=${ALIAS}::memory:\n", "DATABASE_URL", "sqlite::memory:"},
		{"FLUXO_CUSTOM_DRIVER=sqlite\nDATABASE_URL=${FLUXO_CUSTOM_DRIVER}::memory:\n", "DATABASE_URL", "sqlite::memory:"},
		{"DATABASE_URL='literal ${APP_BASE_PATH}'\n", "DATABASE_URL", "literal ${APP_BASE_PATH}"},
	} {
		if got, err := dotenvValue([]byte(input.body), input.key); err != nil || got != input.want {
			t.Fatalf("file-only/literal value: %q %v", got, err)
		}
	}
}

func TestManagedServiceEnvironmentAliasesRefuseEffectiveValueGuessing(t *testing.T) {
	for _, key := range []string{"INVOCATION_ID", "SYSTEMD_EXEC_PID", "JOURNAL_STREAM", "SHELL", "MEMORY_PRESSURE_WATCH", "MEMORY_PRESSURE_WRITE"} {
		input := key + "=sqlite\nDRIVER=${" + key + "}\nDATABASE_URL=${DRIVER}::memory:\n"
		if _, err := ParseEnvValue([]byte(input), "DATABASE_URL"); err == nil {
			t.Fatalf("managed service variable %s was treated as a file-only alias", key)
		}
		if got, err := ParseEnvValue([]byte(input+"INERTIA_SSR=false\n"), "INERTIA_SSR"); err != nil || got != "false" {
			t.Fatal("unused service alias blocked unrelated setting")
		}
	}
	if got, err := ParseEnvValue([]byte("SERVICE_DRIVER=sqlite\nDATABASE_URL=${SERVICE_DRIVER}::memory:\n"), "DATABASE_URL"); err != nil || got != "sqlite::memory:" {
		t.Fatal("ordinary file-only alias refused")
	}
}
