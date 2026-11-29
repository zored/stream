package mediakey

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHandlerDispatchesMediaKeys(t *testing.T) {
	var got []int
	mux := http.NewServeMux()
	mux.HandleFunc("POST /key/{name}", Handler(func(key int) error {
		got = append(got, key)
		return nil
	}))
	for _, name := range []string{"play", "next", "prev", "volup", "voldown", "mute"} {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/key/"+name, nil))
		if response.Code != http.StatusNoContent {
			t.Fatalf("%s: status %d", name, response.Code)
		}
	}
	want := []int{16, 17, 18, 0, 1, 7}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("keys = %v, want %v", got, want)
		}
	}
}
