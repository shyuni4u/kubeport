package api

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/gin-gonic/gin/binding"
	"github.com/stretchr/testify/require"
)

func TestReleaseVersionRange(t *testing.T) {
	for _, n := range []int64{0, -1, 2147483648, 4294967297, -4294967295} {
		raw := []byte(fmt.Sprintf(`{"template":"t","version":%d,"cluster":"c","namespace":"default","name":"r","values":{}}`, n))
		var c createReleaseReq
		if err := json.Unmarshal(raw, &c); err == nil {
			require.Error(t, binding.Validator.ValidateStruct(c))
		}
		var u updateReleaseReq
		if err := json.Unmarshal(raw, &u); err == nil {
			require.Error(t, binding.Validator.ValidateStruct(u))
		}
	}

	for _, n := range []int{1, 2147483647} {
		require.NoError(t, binding.Validator.ValidateStruct(createReleaseReq{Template: "t", Version: n, Cluster: "c", Namespace: "default", Name: "r", Values: json.RawMessage(`{}`)}))
		require.NoError(t, binding.Validator.ValidateStruct(updateReleaseReq{Version: n, Values: json.RawMessage(`{}`)}))
	}
}
