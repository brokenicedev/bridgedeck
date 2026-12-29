//go:build !darwin

package main

import "context"

func share(context.Context, string, string, string, int, bool) { fail("Solo su macOS") }
