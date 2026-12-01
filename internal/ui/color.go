package ui

import (
	"fmt"
	"os"
)

// ANSI color and text-style control sequences.
const (
	resetCode       = "\033[0m"
	boldCode        = "\033[1m"
	dimCode         = "\033[2m"
	redCode         = "\033[31m"
	greenCode       = "\033[32m"
	yellowCode      = "\033[33m"
	blueCode        = "\033[34m"
	magentaCode     = "\033[35m"
	cyanCode        = "\033[36m"
	grayCode        = "\033[90m"
	boldRedCode     = "\033[1;31m"
	boldGreenCode   = "\033[1;32m"
	boldYellowCode  = "\033[1;33m"
	boldMagentaCode = "\033[1;35m"
	boldCyanCode    = "\033[1;36m"
	boldWhiteCode   = "\033[1;37m"
)

// colorEnabled controls whether ANSI color is emitted.
var colorEnabled = checkColorSupport()

func checkColorSupport() bool {
	// Honor NO_COLOR and TERM=dumb.
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	// Disable color when stdout is redirected to a file or pipe.
	fi, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

// SetColorEnabled explicitly enables or disables color for tests or overrides.
func SetColorEnabled(enabled bool) {
	colorEnabled = enabled
}

// IsColorEnabled reports whether color is enabled.
func IsColorEnabled() bool {
	return colorEnabled
}

func wrap(code, s string) string {
	if !colorEnabled || s == "" {
		return s
	}
	return code + s + resetCode
}

// Red colors text red.
func Red(s string) string { return wrap(redCode, s) }

// Green colors text green.
func Green(s string) string { return wrap(greenCode, s) }

// Yellow colors text yellow.
func Yellow(s string) string { return wrap(yellowCode, s) }

// Blue colors text blue.
func Blue(s string) string { return wrap(blueCode, s) }

// Magenta colors text magenta.
func Magenta(s string) string { return wrap(magentaCode, s) }

// Cyan colors text cyan.
func Cyan(s string) string { return wrap(cyanCode, s) }

// Gray colors text gray or dim.
func Gray(s string) string { return wrap(grayCode, s) }

// Bold renders bold text.
func Bold(s string) string { return wrap(boldCode, s) }

// Dim renders dim text.
func Dim(s string) string { return wrap(dimCode, s) }

// BoldRed renders bold red text.
func BoldRed(s string) string { return wrap(boldRedCode, s) }

// BoldGreen renders bold green text.
func BoldGreen(s string) string { return wrap(boldGreenCode, s) }

// BoldYellow renders bold yellow text.
func BoldYellow(s string) string { return wrap(boldYellowCode, s) }

// BoldMagenta renders bold magenta text.
func BoldMagenta(s string) string { return wrap(boldMagentaCode, s) }

// BoldCyan renders bold cyan text.
func BoldCyan(s string) string { return wrap(boldCyanCode, s) }

// BoldWhite renders bold white text.
func BoldWhite(s string) string { return wrap(boldWhiteCode, s) }

// Badge renders a colored, bordered text label.
func Badge(category, text, style string) string {
	content := fmt.Sprintf("[%s: %s]", category, text)
	if category == "" {
		content = fmt.Sprintf("[%s]", text)
	}
	switch style {
	case "red":
		return BoldRed(content)
	case "green":
		return BoldGreen(content)
	case "yellow":
		return BoldYellow(content)
	case "magenta":
		return BoldMagenta(content)
	case "cyan":
		return BoldCyan(content)
	default:
		return Bold(content)
	}
}
