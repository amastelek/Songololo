//go:build testing

package hub_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	beszelTests "github.com/henrygd/beszel/internal/tests"
	"github.com/stretchr/testify/require"
)

// Camera logins are for admins, and a password that is saved never comes back out.
func TestIotLoginsAPI(t *testing.T) {
	hub, handler := firstUserTestMux(t)
	defer hub.Cleanup()
	token := func(mail, role string) string {
		u, err := beszelTests.CreateUser(hub, mail, "password123")
		require.NoError(t, err)
		u.Set("role", role)
		require.NoError(t, hub.Save(u))
		s, err := u.NewAuthToken()
		require.NoError(t, err)
		return s
	}
	call := func(auth, method, url, body string) (int, string) {
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		require.NotContains(t, w.Body.String(), "hunter2")
		return w.Code, w.Body.String()
	}
	const url = "/api/beszel/iot/logins"
	admin, user := token("boss@example.invalid", "admin"), token("user@example.invalid", "user")
	const login = `{"name":"Gate","username":"admin","api":"dahua","password":"hunter2"}`
	for _, auth := range []string{"", user, token("ro@example.invalid", "readonly")} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			code, _ := call(auth, method, url, login)
			require.Contains(t, []int{401, 403}, code)
		}
	}
	code, _ := call(admin, http.MethodPost, url, `{"username":"admin"}`)
	require.Equal(t, 400, code)
	code, body := call(admin, http.MethodPost, url, login)
	require.Equal(t, 200, code, body)
	require.Contains(t, body, `"name":"Gate"`)
	rec, err := hub.FindFirstRecordByData("iot_logins", "name", "Gate")
	require.NoError(t, err)
	require.Equal(t, "hunter2", rec.GetString("password"))

	// an empty password keeps the old one
	code, _ = call(admin, http.MethodPut, url+"/"+rec.Id, `{"name":"Gate","username":"viewer"}`)
	require.Equal(t, 200, code)
	rec, err = hub.FindRecordById("iot_logins", rec.Id)
	require.NoError(t, err)
	require.Equal(t, "viewer", rec.GetString("username"))
	require.Equal(t, "hunter2", rec.GetString("password"))

	// nor through the collections
	for _, auth := range []string{admin, user} {
		for _, c := range []string{"iot_logins", "iot_devices"} {
			code, _ = call(auth, http.MethodGet, "/api/collections/"+c+"/records", "")
			require.Equal(t, 403, code)
		}
	}
	code, _ = call(user, http.MethodDelete, url+"/"+rec.Id, "")
	require.Equal(t, 403, code)
	code, body = call(admin, http.MethodDelete, url+"/"+rec.Id, "")
	require.Equal(t, 200, code)
	require.Equal(t, "[]", strings.TrimSpace(body))
	code, body = call(user, http.MethodGet, "/api/beszel/iot", "")
	require.Equal(t, 200, code, body)
}
