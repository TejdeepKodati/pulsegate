package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServerlessHandlerHealthAndSimulate(t *testing.T) {
	reqHealth := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	recHealth := httptest.NewRecorder()
	Handler(recHealth, reqHealth)
	if recHealth.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/health, got %d", recHealth.Code)
	}

	reqSim := httptest.NewRequest(http.MethodPost, "/api/simulate", strings.NewReader(`{"count":10}`))
	recSim := httptest.NewRecorder()
	Handler(recSim, reqSim)
	if recSim.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/simulate, got %d: %s", recSim.Code, recSim.Body.String())
	}
	if !strings.Contains(recSim.Body.String(), `"simulatedCount":10`) {
		t.Fatalf("expected simulatedCount=10 in response: %s", recSim.Body.String())
	}
}
