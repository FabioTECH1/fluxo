package server

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestSplitSiteCommand(t *testing.T) {
	const phpCode = `echo "PHP: ", PHP_VERSION, "\nConfig: ", php_ini_loaded_file(), "\nFile limit: ", ini_get("upload_max_filesize"), "\nRequest limit: ", ini_get("post_max_size"), "\n";`
	tests := []struct {
		name    string
		command string
		want    []string
	}{
		{"inline PHP", "php -r '" + phpCode + "'", []string{"php", "-r", phpCode}},
		{"ordinary command", "  artisan route:list --json ", []string{"artisan", "route:list", "--json"}},
		{"quotes and escapes", `tool --title="two words" two\ words "a \"quote\" and \n" '' 'C:\tmp folder'`, []string{"tool", "--title=two words", "two words", "a \"quote\" and \\n", "", `C:\tmp folder`}},
		{"literal shell syntax", `echo "$HOME" '*.php' $(pwd) | >`, []string{"echo", "$HOME", "*.php", "$(pwd)", "|", ">"}},
		{"unclosed single quote", "echo 'unfinished", nil},
		{"unclosed double quote", `echo "unfinished`, nil},
		{"unfinished escape", `echo unfinished\`, nil},
		{"missing executable", `'' argument`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := splitSiteCommand(tt.command)
			if (err != nil) != (tt.want == nil) || !slices.Equal(got, tt.want) {
				t.Fatalf("splitSiteCommand(%q) = %q, %v; want %q", tt.command, got, err, tt.want)
			}
		})
	}
}

func TestWordPressCommandPathPreservesArgumentsOnRerun(t *testing.T) {
	const webRoot = "/home/fluxo/example.com/client's site"
	tests := []struct {
		command string
		want    []string
	}{
		{`wp post list --search="hello world"`, []string{"wp", "post", "list", "--search=hello world", "--path=" + webRoot}},
		{`wp post list --path "/home/fluxo/example.com/custom root"`, []string{"wp", "post", "list", "--path", "/home/fluxo/example.com/custom root"}},
		{`wp post list --path="/home/fluxo/example.com/custom root"`, []string{"wp", "post", "list", "--path=/home/fluxo/example.com/custom root"}},
		{`php -r 'echo "Hello world";'`, []string{"php", "-r", `echo "Hello world";`}},
	}
	for _, tt := range tests {
		t.Run(tt.command, func(t *testing.T) {
			parts, err := splitSiteCommand(tt.command)
			if err != nil {
				t.Fatal(err)
			}
			recorded, parts := appendWPCLIPath(tt.command, parts, webRoot)
			if !slices.Equal(parts, tt.want) {
				t.Fatalf("resolved arguments = %q, want %q", parts, tt.want)
			}
			rerun, err := splitSiteCommand(recorded)
			if err != nil || !slices.Equal(rerun, tt.want) {
				t.Fatalf("recorded command %q parses as %q, %v; want %q", recorded, rerun, err, tt.want)
			}
		})
	}
}

func TestExecuteCommandRejectsUnclosedQuotesBeforeCreatingHistory(t *testing.T) {
	server, siteID := setupCommandsTest(t)
	for _, stream := range []bool{false, true} {
		body := `{"command":"php -r 'echo 1;","stream":` + strconv.FormatBool(stream) + "}"
		request := httptest.NewRequest(http.MethodPost, "/api/v1/sites/1/commands", strings.NewReader(body))
		request.SetPathValue("id", strconv.Itoa(siteID))
		response := httptest.NewRecorder()
		server.handleExecuteCommand().ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "Close the quoted argument") {
			t.Fatalf("stream=%t returned %d %q, want quote validation error", stream, response.Code, response.Body.String())
		}
	}
	assertCommandCount(t, siteID, 0)
}
