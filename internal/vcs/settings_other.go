//go:build !windows

package vcs

func systemConfigDir() string { return "/etc" }
