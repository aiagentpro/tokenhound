package cli

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// quotePath is a path as messages show it: with forward slashes, so a Windows path
// reads "C:/Users/me/r.json" and not strconv.Quote's "C:\\Users\\me\\r.json", then
// quoted so a control character in the name never reaches the terminal raw.
func quotePath(p string) string { return strconv.Quote(filepath.ToSlash(p)) }

// usageError is a command line mistake: printed as one line plus the correct form,
// exit 2. Its message is built only from fixed TokenHound text and the user's own
// input, never from foreign error text (AD-3).
type usageError struct {
	msg string
	// form replaces the verb's usage line as the correct form, when set.
	form string
}

func (e *usageError) Error() string { return e.msg }

func usageErrorf(format string, args ...any) error {
	return &usageError{msg: fmt.Sprintf(format, args...)}
}

// exitError ends a run with code and prints nothing: the outcome was already
// written (for example findings that match fail_on).
type exitError struct{ code int }

func (e *exitError) Error() string { return "exit " + strconv.Itoa(e.code) }

// configError is a configuration that cannot be used: one "Error: <issue>" line per
// issue without a usage line, exit 2. Issues never carry config values.
type configError struct{ lines []string }

func (e *configError) Error() string { return strings.Join(e.lines, "\n") }

// fatalError is a runtime failure: printed as one line without a usage line, exit 2.
type fatalError struct{ msg string }

func (e *fatalError) Error() string { return e.msg }

// noArgs rejects positional arguments the way cobra.NoArgs does, as a usage error.
// On the root it reports an unknown verb.
func noArgs(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return usageErrorf("unknown command %q for %q", args[0], cmd.CommandPath())
	}
	return nil
}

// flagError turns a pflag parse error into a usage error. The message is rebuilt from
// the typed error's fields (the user's input), so no foreign error text is read.
func flagError(_ *cobra.Command, err error) error {
	if errors.Is(err, pflag.ErrHelp) {
		return err
	}
	var notExist *pflag.NotExistError
	var valueRequired *pflag.ValueRequiredError
	var invalidValue *pflag.InvalidValueError
	var invalidSyntax *pflag.InvalidSyntaxError
	switch {
	case errors.As(err, &notExist):
		if short := notExist.GetSpecifiedShortnames(); short != "" {
			return usageErrorf("unknown shorthand flag: %q in -%s", firstRune(notExist.GetSpecifiedName()), short)
		}
		return usageErrorf("unknown flag: --%s", notExist.GetSpecifiedName())
	case errors.As(err, &valueRequired):
		if short := valueRequired.GetSpecifiedShortnames(); short != "" {
			return usageErrorf("flag needs an argument: %q in -%s", firstRune(valueRequired.GetSpecifiedName()), short)
		}
		return usageErrorf("flag needs an argument: --%s", valueRequired.GetSpecifiedName())
	case errors.As(err, &invalidValue):
		name := "--" + invalidValue.GetFlag().Name
		return usageErrorf("invalid argument %q for %q flag", invalidValue.GetValue(), name)
	case errors.As(err, &invalidSyntax):
		return usageErrorf("bad flag syntax: %s", invalidSyntax.GetSpecifiedFlag())
	}
	return &usageError{msg: "invalid command line"}
}

func firstRune(s string) rune {
	for _, r := range s {
		return r
	}
	return '?'
}
