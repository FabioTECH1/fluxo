package server

import (
	"errors"
	"strings"
	"unicode"
)

// splitSiteCommand handles quotes and escapes for a single executable and its
// arguments. Shell operators and expansion syntax remain ordinary characters.
func splitSiteCommand(input string) ([]string, error) {
	var parts []string
	var argument strings.Builder
	var quote rune
	var escaped, inArgument bool

	for _, ch := range input {
		if escaped {
			if quote == '"' && !strings.ContainsRune("\"\\$`", ch) {
				argument.WriteByte('\\')
			}
			argument.WriteRune(ch)
			escaped = false
			continue
		}

		switch {
		case ch == '\\' && quote != '\'':
			escaped = true
		case quote != 0:
			if ch == quote {
				quote = 0
			} else {
				argument.WriteRune(ch)
			}
		case ch == '\'' || ch == '"':
			quote = ch
		case unicode.IsSpace(ch):
			if inArgument {
				parts = append(parts, argument.String())
				argument.Reset()
				inArgument = false
			}
			continue
		default:
			argument.WriteRune(ch)
		}
		inArgument = true
	}

	if quote != 0 {
		return nil, errors.New("Close the quoted argument before running the command")
	}
	if escaped {
		return nil, errors.New("Complete the escape or remove the trailing backslash")
	}
	if inArgument {
		parts = append(parts, argument.String())
	}
	if len(parts) == 0 || parts[0] == "" {
		return nil, errors.New("Enter a command to run")
	}
	return parts, nil
}

// quoteSiteCommandArgument keeps generated arguments intact when users rerun a
// recorded command.
func quoteSiteCommandArgument(argument string) string {
	if argument != "" && strings.IndexFunc(argument, func(ch rune) bool {
		return unicode.IsSpace(ch) || strings.ContainsRune("'\"\\", ch)
	}) < 0 {
		return argument
	}
	return "'" + strings.ReplaceAll(argument, "'", "'\\''") + "'"
}
