package grpc

import (
	"go.unistack.org/micro/v5/metadata"
	"go.unistack.org/micro/v5/server"
)

var _ server.Response = &rpcResponse{}

// rpcResponse is a server.Response carrier. The grpc dispatcher fills Body()
// with the handler's reply before it is sent over the wire.
type rpcResponse struct {
	header metadata.Metadata
	body   any
	method string
}

func (r *rpcResponse) Header() metadata.Metadata {
	return r.header
}

func (r *rpcResponse) Body() any {
	return r.body
}

func (r *rpcResponse) Method() string {
	return r.method
}
