package good

import (
	"context"
	"database/sql/driver"
	"rpc"
)

func Logf(format string, args ...any) {}

func Identity[T any](v T) T { return v }

func Value(v driver.Value) {}

type valueCtx struct{ context.Context }

func (valueCtx) Value(key any) any { return nil }

type ID struct{}

func (*ID) Scan(src any) error { return nil }

var callback = func(v any) {}

//antislop:allow anyparam the JSON encoder owns this boundary
func Encode(v any) {}

func Print(s interface{ String() string }) {}

type server struct{}

func (server) intercept(ctx context.Context, req any, next rpc.Handler) (any, error) {
	return next(ctx, req)
}

var _ rpc.Interceptor = server{}.intercept
