package ui

import (
	"fmt"
	"os"
)

// ANSI 颜色与修饰控制码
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

// colorEnabled 标识当前是否输出 ANSI 颜色
var colorEnabled = checkColorSupport()

func checkColorSupport() bool {
	// 用户明确禁用颜色: NO_COLOR 规范或 TERM=dumb
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	// 检查标准输出是否为字符终端 (重定向至文件或管道时自动禁用)
	fi, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

// SetColorEnabled 允许手动开启或禁用颜色 (常用于单测或强制颜色标志)
func SetColorEnabled(enabled bool) {
	colorEnabled = enabled
}

// IsColorEnabled 返回当前是否启用了颜色
func IsColorEnabled() bool {
	return colorEnabled
}

func wrap(code, s string) string {
	if !colorEnabled || s == "" {
		return s
	}
	return code + s + resetCode
}

// Red 返回红色文本
func Red(s string) string { return wrap(redCode, s) }

// Green 返回绿色文本
func Green(s string) string { return wrap(greenCode, s) }

// Yellow 返回黄色文本
func Yellow(s string) string { return wrap(yellowCode, s) }

// Blue 返回蓝色文本
func Blue(s string) string { return wrap(blueCode, s) }

// Magenta 返回洋红色文本
func Magenta(s string) string { return wrap(magentaCode, s) }

// Cyan 返回青色文本
func Cyan(s string) string { return wrap(cyanCode, s) }

// Gray 返回灰色/暗色文本
func Gray(s string) string { return wrap(grayCode, s) }

// Bold 返回粗体文本
func Bold(s string) string { return wrap(boldCode, s) }

// Dim 返回暗淡文本
func Dim(s string) string { return wrap(dimCode, s) }

// BoldRed 返回粗体红色文本
func BoldRed(s string) string { return wrap(boldRedCode, s) }

// BoldGreen 返回粗体绿色文本
func BoldGreen(s string) string { return wrap(boldGreenCode, s) }

// BoldYellow 返回粗体黄色文本
func BoldYellow(s string) string { return wrap(boldYellowCode, s) }

// BoldMagenta 返回粗体洋红色文本
func BoldMagenta(s string) string { return wrap(boldMagentaCode, s) }

// BoldCyan 返回粗体青色文本
func BoldCyan(s string) string { return wrap(boldCyanCode, s) }

// BoldWhite 返回粗体白色文本
func BoldWhite(s string) string { return wrap(boldWhiteCode, s) }

// Badge 生成带颜色边框与背景感的醒目标签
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
