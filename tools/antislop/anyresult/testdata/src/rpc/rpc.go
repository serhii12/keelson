package rpc

import "context"

type Handler func(ctx context.Context, req any) (any, error)

type Interceptor func(ctx context.Context, req any, next Handler) (any, error)

type Spec struct {
	Run func(n int) (any, error)
}
