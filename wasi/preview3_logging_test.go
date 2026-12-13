package wasi_test

import (
	"bytes"
	"testing"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/wasi"
)

func TestPreview3Logging(t *testing.T) {
	var stdout, stderr bytes.Buffer
	i := preview3Guest(t, &wasi.Config{Stdout: &stdout, Stderr: &stderr}, `(component
	  (import "wasi:logging/logging" (instance $logging
	    (type $severity (enum "trace" "debug" "info" "warn" "error" "critical"))
	    (export "level" (type $level (eq $severity)))
	    (export "log" (func (param "level" $level) (param "context" string) (param "message" string)))))
	  (export "log" (func $logging "log")))`)
	log := i.ExportedFunc("log")
	for level, group := range map[uint32]string{2: "", 3: "parser"} {
		if _, err := log.Call(t.Context(), wacogo.NewValEnum(level), wacogo.ValString(group), wacogo.ValString("hello")); err != nil {
			t.Fatal(err)
		}
	}
	if stdout.String() != "info: hello\n" || stderr.String() != "warn [parser]: hello\n" {
		t.Fatalf("stdout %q, stderr %q", stdout.String(), stderr.String())
	}
}
