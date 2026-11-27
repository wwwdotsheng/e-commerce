package tests

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/onsi/ginkgo/v2"
)

// Exercises the real login helper without the integration suite or external services.
func TestLoginDiagnosticsDoNotExposeCredentials(t *testing.T) {
	previous := testRouter
	t.Cleanup(func() { testRouter = previous })
	testRouter = gin.New()
	credentials := []string{"sentinel-access", "sentinel-refresh", "sentinel-password", "sentinel-cookie", "sentinel-authorization"}
	testRouter.POST("/api/v1/auth/login", func(c *gin.Context) {
		c.Header("Set-Cookie", "session="+credentials[3])
		c.Header("Authorization", credentials[4])
		c.JSON(http.StatusOK, gin.H{"code": "000000", "data": gin.H{
			"access_token": credentials[0], "refresh_token": credentials[1], "password": credentials[2],
		}})
	})
	var captured bytes.Buffer
	ginkgo.GinkgoWriter.TeeTo(&captured)
	t.Cleanup(ginkgo.GinkgoWriter.ClearTeeWriters)
	w, response := doLogin("logging@example.com", credentials[2])
	var pair LoginData
	if err := json.Unmarshal(response.Data, &pair); err != nil {
		t.Fatal("login helper must preserve valid JSON")
	}
	if w.Code != http.StatusOK || pair.AccessToken != credentials[0] || pair.RefreshToken != credentials[1] {
		t.Fatal("login helper must preserve authentication response")
	}
	for _, secret := range credentials {
		if strings.Contains(captured.String(), secret) {
			t.Fatal("login diagnostics exposed a credential")
		}
	}
	if !strings.Contains(captured.String(), "HTTP 200, business code 000000") {
		t.Fatal("login diagnostics must retain status and business code")
	}
}
