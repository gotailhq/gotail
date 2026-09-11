package hooks

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestHookOrderAndResults(t *testing.T) {
	defer Reset()
	RegisterHook(HookAfterPageSave, func(ctx context.Context, args ...any) any { return "first" })
	RegisterHook(HookAfterPageSave, func(ctx context.Context, args ...any) any { return "second" })

	res := ExecuteHooks(context.Background(), HookAfterPageSave, "arg")
	if len(res) != 2 || res[0] != "first" || res[1] != "second" {
		t.Errorf("results = %v", res)
	}
	if RegisteredCount(HookAfterPageSave) != 2 {
		t.Errorf("count = %d", RegisteredCount(HookAfterPageSave))
	}
}

func TestHookAbortOnError(t *testing.T) {
	defer Reset()
	RegisterHook(HookBeforePageDelete, func(ctx context.Context, args ...any) any { return nil })
	RegisterHook(HookBeforePageDelete, func(ctx context.Context, args ...any) any { return errors.New("stop") })

	res := ExecuteHooks(context.Background(), HookBeforePageDelete)
	if len(res) != 1 {
		t.Fatalf("expected single abort result, got %v", res)
	}
	err, ok := res[0].(error)
	if !ok || err == nil || !strings.Contains(err.Error(), "aborted") {
		t.Errorf("abort error = %v", res[0])
	}
}
