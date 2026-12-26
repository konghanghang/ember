package device

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/konghang/ember/backend/internal/models"
)

func TestOperatorActionsHideBotActor(t *testing.T) {
	id := "telegram_bot:123456789"
	response := DeviceActionsResponse{Data: []models.DeviceAction{{OperatorID: &id, Action: "logout"}, {Action: "blacklist"}}}
	response.RedactBotActors()
	raw, err := json.Marshal(response)
	if err != nil || strings.Contains(string(raw), "123456789") || !strings.Contains(string(raw), "telegram_bot") || id != "telegram_bot:123456789" {
		t.Fatal("unexpected operator action history")
	}
}

func TestOperatorDevicePermissionsAndEndpoint(t *testing.T) {
	svc := &DeviceService{buildDeviceItemsFn: func() ([]DeviceItem, error) {
		return []DeviceItem{{DeviceID: "a", RemoteEndpoint: "192.0.2.1", operatorTarget: true}, {DeviceID: "b", RemoteEndpoint: "[2001:db8::1]:123"}}, nil
	}}
	out, err := svc.GetDevices(GetDevicesRequest{Operator: true})
	if err != nil || !*out.Data[0].CanLogout || *out.Data[1].CanLogout || out.Data[0].RemoteEndpoint != "192.0.2.***" || out.Data[1].RemoteEndpoint != "2001:db8:0:***" {
		t.Fatal("operator device projection")
	}
	out, err = svc.GetDevices(GetDevicesRequest{})
	if err != nil || out.Data[0].CanLogout != nil || out.Data[0].RemoteEndpoint != "192.0.2.1" {
		t.Fatal("administrator view changed")
	}
}
