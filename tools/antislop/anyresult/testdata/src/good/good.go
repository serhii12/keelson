package good

import (
	"context"
	"database/sql/driver"
	"rpc"
)

type valueCtx struct{ context.Context }

func (valueCtx) Value(key any) any { return nil }

func Get() driver.Value { return nil }

func Identity[T any](v T) T { return v }

var newBuffer = func() any { return nil }

//antislop:allow anyresult sync.Pool needs this exact constructor type
func New() any { return nil }

func Stringer() interface{ String() string } { return nil }

func handle(ctx context.Context, req any) (any, error) { return req, nil }

var _ rpc.Handler = handle

func run(n int) (any, error) { return n, nil }

var _ = rpc.Spec{Run: run}
