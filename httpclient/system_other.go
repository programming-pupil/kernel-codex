//go:build !darwin && !linux

package httpclient

import "runtime"

func osName() string { return runtime.GOOS }

func osVersion() string { return "" }
