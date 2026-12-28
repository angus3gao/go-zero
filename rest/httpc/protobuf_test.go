package httpc

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	gogo "github.com/gogo/protobuf/proto"
	"github.com/gogo/protobuf/types"
	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/rest/handler"
	"github.com/zeromicro/go-zero/rest/httpx"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

func TestProtobufRoundTrip(t *testing.T) {
	for _, tc := range []struct{ src, dst gogo.Message }{
		{wrapperspb.String("hello"), &wrapperspb.StringValue{}},
		{&types.StringValue{Value: "hello"}, &types.StringValue{}},
	} {
		req, err := buildProtoRequest(t.Context(), http.MethodPost, "http://localhost", nil, tc.src)
		require.NoError(t, err)
		require.NoError(t, httpx.ParsePbBody(req, tc.dst))
		w := httptest.NewRecorder()
		httpx.OkPbCtx(t.Context(), w, tc.dst)
		require.Equal(t, []byte("\x0a\x05hello"), w.Body.Bytes())
	}
}

func TestProtobufErrorResponse(t *testing.T) {
	httpx.SetErrorPbHandlerCtx(func(_ context.Context, err error) (int, gogo.Message) {
		return http.StatusConflict, wrapperspb.String(err.Error())
	})
	defer httpx.SetErrorPbHandlerCtx(nil)
	w := httptest.NewRecorder()
	httpx.ErrorPbCtx(t.Context(), w, errors.New("bad"))
	require.Equal(t, http.StatusConflict, w.Code)
	require.Contains(t, w.Header().Get("Content-Type"), "application/pb")
	require.Equal(t, "\x0a\x03bad", w.Body.String())
}

func TestProtobufReadLimit(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/", io.NopCloser(bytes.NewBufferString("\x0a\x03bad")))
	r.ContentLength = -1
	var err error
	handler.MaxBytesHandler(4)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err = httpx.ParsePbBody(r, &wrapperspb.StringValue{})
	})).ServeHTTP(httptest.NewRecorder(), r)
	var limit *http.MaxBytesError
	require.ErrorAs(t, err, &limit)
	require.Equal(t, int64(4), limit.Limit)
}
