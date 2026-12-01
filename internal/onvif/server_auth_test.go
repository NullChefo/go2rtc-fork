package onvif

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	ponvif "github.com/AlexxIT/go2rtc/pkg/onvif"
	"github.com/stretchr/testify/require"
)

// TestEmulatedDeviceAuth: /onvif/ is exempt from API Basic auth, so the
// main-port per-device emulation must enforce the global ONVIF WS-Security
// credentials itself, while the dedicated `listen` port stays open (NVRs are
// adopted there with any username/password).
func TestEmulatedDeviceAuth(t *testing.T) {
	dev, err := ponvif.NewDevice(ponvif.DeviceConfig{URL: "onvif://127.0.0.1"})
	require.NoError(t, err)

	devicesMu.Lock()
	devices["camauth"] = dev
	deviceStreams["camauth"] = []profileStream{{token: "000", stream: "camauth"}}
	devicesMu.Unlock()
	t.Cleanup(func() {
		devicesMu.Lock()
		delete(devices, "camauth")
		delete(deviceStreams, "camauth")
		devicesMu.Unlock()
	})

	prev := auth
	auth = ponvif.NewAuth("admin", "secret")
	t.Cleanup(func() { auth = prev })

	soap := func(h http.Handler, path, body string, user *url.Userinfo) *httptest.ResponseRecorder {
		e := ponvif.NewEnvelopeWithUser(user)
		e.Append(body)
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(e.Bytes())))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	router := http.HandlerFunc(onvifRouter)
	const getProfiles = `<trt:GetProfiles xmlns:trt="http://www.onvif.org/ver10/media/wsdl"/>`

	// no credentials -> NotAuthorized fault
	w := soap(router, "/onvif/camauth/media_service", getProfiles, nil)
	require.Equal(t, http.StatusUnauthorized, w.Code)
	require.Contains(t, w.Body.String(), "ter:NotAuthorized")

	// wrong password -> NotAuthorized fault
	w = soap(router, "/onvif/camauth/media_service", getProfiles, url.UserPassword("admin", "nope"))
	require.Equal(t, http.StatusUnauthorized, w.Code)

	// valid WS-Security digest -> served by the emulation
	w = soap(router, "/onvif/camauth/media_service", getProfiles, url.UserPassword("admin", "secret"))
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), "GetProfilesResponse")
	require.Contains(t, w.Body.String(), `token="000"`)

	// pre-auth discovery operations stay open, like onvifDeviceService
	w = soap(router, "/onvif/camauth/device_service",
		`<tds:GetSystemDateAndTime xmlns:tds="http://www.onvif.org/ver10/device/wsdl"/>`, nil)
	require.NotEqual(t, http.StatusUnauthorized, w.Code)

	// dedicated listener handler is not gated
	w = soap(deviceONVIFHandler("camauth", dev), "/onvif/media_service", getProfiles, nil)
	require.Equal(t, http.StatusOK, w.Code)

	// without global credentials the main-port emulation is open, as before
	auth = nil
	w = soap(router, "/onvif/camauth/media_service", getProfiles, nil)
	require.Equal(t, http.StatusOK, w.Code)
}
