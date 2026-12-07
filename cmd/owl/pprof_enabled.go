//go:build owldebug

package main

import (
	"flag"
	"fmt"
	"net/http"
	_ "net/http/pprof"
	"os"
)

var enablePprof bool

func registerDebugFlags() {
	flag.BoolVar(&enablePprof, "pprof", false, "Serve net/http/pprof on 127.0.0.1:6060 (owldebug build only)")
}

func startDebugServices() {
	if !enablePprof {
		return
	}
	go func() {
		if err := http.ListenAndServe("127.0.0.1:6060", nil); err != nil {
			fmt.Fprintf(os.Stderr, "pprof server error: %v\n", err)
		}
	}()
}
