//go:build !linux

package main

import "context"

func manageProcess(context.Context, int, func(engineLoad)) func() { return func() {} }
