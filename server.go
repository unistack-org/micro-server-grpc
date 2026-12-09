package grpc

// Copyright 2009 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.
//
// Meh, we need to get rid of this shit

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"unicode"
	"unicode/utf8"

	"go.unistack.org/micro/v5/server"
)

// Precompute the reflect type for error. Can't use error directly
// because Typeof takes an empty interface value. This is annoying.
var typeOfError = reflect.TypeOf((*error)(nil)).Elem()

type methodType struct {
	ArgType     reflect.Type
	ReplyType   reflect.Type
	ContextType reflect.Type
	method      reflect.Method
	stream       bool
	serverStream bool // stream direction: server sends, client receives (serverStream = true)
}

// type reflectionType func(context.Context, server.Stream) error

type service struct {
	typ    reflect.Type
	method map[string]*methodType
	rcvr   reflect.Value
	name   string
}

// server represents an RPC Server.
type rServer struct {
	serviceMap map[string]*service
	mu         sync.RWMutex
	// reflection bool
}

// Is this an exported - upper case - name?
func isExported(name string) bool {
	r, _ := utf8.DecodeRuneInString(name)
	return unicode.IsUpper(r)
}

// Is this type exported or a builtin?
func isExportedOrBuiltinType(t reflect.Type) bool {
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	// PkgPath will be non-empty even for an exported type,
	// so we need to check the type name as well.
	return isExported(t.Name()) || t.PkgPath() == ""
}

// prepareEndpoint() returns a methodType for the provided method or nil
// in case if the method was unsuitable.
//
// Generated handler contract (protoc-gen-go-micro v5):
//   - unary:            func(ctx, req *In) (*Out, error)                -> 3 in, 2 out
//   - server streaming: func(ctx, req *In, stream server.Stream) error  -> 4 in, 1 out
//   - client/bidi:      func(ctx, stream server.Stream) error           -> 3 in, 1 out
func prepareEndpoint(method reflect.Method) (*methodType, error) {
	mtype := method.Type
	mname := method.Name
	var replyType, argType, contextType reflect.Type
	var stream, serverStream bool

	// Endpoint() must be exported.
	if method.PkgPath != "" {
		return nil, fmt.Errorf("Endpoint must be exported")
	}

	streamType := reflect.TypeOf((*server.Stream)(nil)).Elem()

	switch mtype.NumIn() {
	case 3:
		contextType = mtype.In(1)
		if mtype.NumOut() == 2 {
			// unary: (rcvr, ctx, *In) -> (*Out, error)
			argType = mtype.In(2)
			replyType = mtype.Out(0)

			// First arg need not be a pointer.
			if !isExportedOrBuiltinType(argType) {
				return nil, fmt.Errorf("%v argument type not exported: %v", mname, argType)
			}
			if replyType.Kind() != reflect.Ptr {
				return nil, fmt.Errorf("method %v reply type not a pointer: %v", mname, replyType)
			}
			// Reply type must be exported.
			if !isExportedOrBuiltinType(replyType) {
				return nil, fmt.Errorf("%v reply type not exported: %v", mname, replyType)
			}
			// The second return value must be error.
			if returnType := mtype.Out(1); returnType != typeOfError {
				return nil, fmt.Errorf("method %v returns %v not error", mname, returnType.String())
			}
		} else {
			// client-streaming or bidi: (rcvr, ctx, stream) -> error
			argType = mtype.In(2)
			stream = true
			// check stream type
			if !argType.Implements(streamType) {
				return nil, fmt.Errorf("%v argument does not implement Streamer interface: %v", mname, argType)
			}
		}
	case 4:
		// server-streaming: (rcvr, ctx, *In, stream) -> error
		argType = mtype.In(2)
		contextType = mtype.In(1)
		stream = true
		serverStream = true

		// First arg need not be a pointer.
		if !isExportedOrBuiltinType(argType) {
			return nil, fmt.Errorf("%v argument type not exported: %v", mname, argType)
		}
		// stream must be the last argument
		if !mtype.In(3).Implements(streamType) {
			return nil, fmt.Errorf("%v argument does not implement Streamer interface: %v", mname, mtype.In(3))
		}
	default:
		return nil, fmt.Errorf("method %v of %v has wrong number of ins: %v", mname, mtype, mtype.NumIn())
	}

	// Streaming endpoints need exactly one out.
	if stream {
		if mtype.NumOut() != 1 {
			return nil, fmt.Errorf("method %v has wrong number of outs: %v", mname, mtype.NumOut())
		}
		if returnType := mtype.Out(0); returnType != typeOfError {
			return nil, fmt.Errorf("method %v returns %v not error", mname, returnType.String())
		}
	}
	return &methodType{method: method, ArgType: argType, ReplyType: replyType, ContextType: contextType, stream: stream, serverStream: serverStream}, nil
}

func (s *rServer) register(rcvr interface{}) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.serviceMap == nil {
		s.serviceMap = make(map[string]*service)
	}
	srv := &service{}
	srv.typ = reflect.TypeOf(rcvr)
	srv.rcvr = reflect.ValueOf(rcvr)
	sname := reflect.Indirect(srv.rcvr).Type().Name()
	if sname == "" {
		return fmt.Errorf("rpc: no service name for type %v", srv.typ.String())
	}
	if !isExported(sname) {
		return fmt.Errorf("rpc Register: type %s is not exported", sname)
	}
	if _, present := s.serviceMap[sname]; present {
		return fmt.Errorf("rpc: service already defined: %s", sname)
	}
	srv.name = sname
	srv.method = make(map[string]*methodType)

	// Install the methods
	for m := 0; m < srv.typ.NumMethod(); m++ {
		method := srv.typ.Method(m)
		mt, err := prepareEndpoint(method)
		if mt != nil && err == nil {
			srv.method[method.Name] = mt
		} else if err != nil {
			return err
		}
	}

	if len(srv.method) == 0 {
		return fmt.Errorf("rpc Register: type %s has no exported methods of suitable type", sname)
	}
	s.serviceMap[srv.name] = srv
	return nil
}

func (m *methodType) prepareContext(ctx context.Context) reflect.Value {
	if contextv := reflect.ValueOf(ctx); contextv.IsValid() {
		return contextv
	}
	return reflect.Zero(m.ContextType)
}
