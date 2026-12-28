package encoding

import (
	"errors"
	"reflect"

	gogo "github.com/gogo/protobuf/proto"
	"google.golang.org/protobuf/proto"
)

// Modern generated messages also implement gogo.Message, but the gogo
// reflection codec cannot interpret their internal fields.
func MarshalPb(v gogo.Message) ([]byte, error) {
	if msg, ok := v.(proto.Message); ok {
		return proto.Marshal(msg)
	}
	return gogo.Marshal(v)
}

func UnmarshalPb(data []byte, v gogo.Message) error {
	if v == nil || reflect.ValueOf(v).Kind() != reflect.Pointer || reflect.ValueOf(v).IsNil() {
		return errors.New("expected a non-nil protobuf message pointer")
	}
	if msg, ok := v.(proto.Message); ok {
		return proto.Unmarshal(data, msg)
	}
	return gogo.Unmarshal(data, v)
}
