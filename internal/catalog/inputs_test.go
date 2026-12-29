package catalog

import (
	"encoding/json"
	"slices"
	"testing"
)

// inputsAppsJSON — каталог с параметрами: alpha (обязательный публичный),
// beta (обязательный приватный), delta (необязательный приватный), gamma (без).
const inputsAppsJSON = `{"apps": [
 {"id": "alpha", "name": "Alpha", "category": "Test", "port": 9001, "inputs": [
   {"key": "host", "prompt": "Host name", "help": "Host for the app", "required": true}
 ]},
 {"id": "beta", "name": "Beta", "category": "Test", "port": 9002, "inputs": [
   {"key": "token", "prompt": "API token", "required": true, "private": true}
 ]},
 {"id": "delta", "name": "Delta", "category": "Test", "port": 9004, "inputs": [
   {"key": "secret", "prompt": "Optional secret", "required": false, "private": true}
 ]},
 {"id": "gamma", "name": "Gamma", "category": "Test", "port": 9003, "inputs": []}
]}`

// newInputsService — сервис с фейковым Runner и каталогом inputsAppsJSON.
func newInputsService(t *testing.T) (*Service, *fakeRun) {
	t.Helper()
	fake := newFakeRun()
	fake.appsJSON = inputsAppsJSON
	fake.ssOut = ""
	fake.dockerOut = ""
	svc, err := New(Config{Run: fake, Home: t.TempDir()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	svc.bindPort = func(int) error { return nil }
	return svc, fake
}

// TestInputsModesAndSnapshot — приложение с обязательным публичным параметром
// доступно с доски (inputs в снимке), с обязательным приватным — manual.
func TestInputsModesAndSnapshot(t *testing.T) {
	svc, _ := newInputsService(t)
	snap, err := svc.snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	alpha := rowByID(t, snap, "alpha")
	if alpha.Mode != "available" {
		t.Errorf("alpha.mode = %q, ожидалось available", alpha.Mode)
	}
	if len(alpha.Inputs) != 1 || alpha.Inputs[0].Key != "host" || !alpha.Inputs[0].Required || alpha.Inputs[0].Private {
		t.Errorf("alpha.inputs = %+v", alpha.Inputs)
	}
	if alpha.Inputs[0].Prompt != "Host name" || alpha.Inputs[0].Help != "Host for the app" {
		t.Errorf("alpha.inputs[0] = %+v", alpha.Inputs[0])
	}
	if beta := rowByID(t, snap, "beta"); beta.Mode != "manual" {
		t.Errorf("beta.mode = %q, ожидалось manual (обязательный приватный параметр)", beta.Mode)
	}
	if delta := rowByID(t, snap, "delta"); delta.Mode != "available" {
		t.Errorf("delta.mode = %q, ожидалось available (приватный необязательный)", delta.Mode)
	}
	if gamma := rowByID(t, snap, "gamma"); len(gamma.Inputs) != 0 {
		t.Errorf("gamma.inputs = %+v, ожидалось пусто", gamma.Inputs)
	}
}

// TestPlanInputsValidation — 409 на отсутствующие/лишние/приватные параметры.
func TestPlanInputsValidation(t *testing.T) {
	cases := []struct {
		name   string
		id     string
		inputs string
		want   string
	}{
		{"без обязательного", "alpha", "", "Укажите параметр: host — Host name."},
		{"неизвестный ключ", "alpha", "nope=1", "Неизвестный параметр: nope."},
		{"приватный", "delta", "secret=abc", "Параметр secret приватный: задайте его на сервере через self-host install --set-file."},
		{"без равно", "alpha", "host", "Параметр должен быть в виде key=value: host"},
		{"пустое значение", "alpha", "host= ", "Укажите значение параметра host."},
		{"дубль", "alpha", "host=a\nhost=b", "Параметр host указан дважды."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, _ := newInputsService(t)
			body := jsonBody(t, map[string]any{"id": tc.id, "port": 12586, "inputs": tc.inputs})
			_, err := svc.operation("/plan", body)
			if msg := rejectedMessage(t, err); msg != tc.want {
				t.Errorf("plan(%q): %q, ожидалось %q", tc.inputs, msg, tc.want)
			}
		})
	}
	// manual-приложение (обязательный приватный) — прежний ответ.
	svc, _ := newInputsService(t)
	_, err := svc.operation("/plan", jsonBody(t, map[string]any{"id": "beta", "port": 12586}))
	if msg := rejectedMessage(t, err); msg != "Для приложения нужна отдельная настройка." {
		t.Errorf("plan(beta): %q", msg)
	}
}

// TestPlanAndInstallWithInputs — --set <id>.<key>=<value> уходит в doctor и
// install; план запоминает параметры, /install запускает установку с ними.
func TestPlanAndInstallWithInputs(t *testing.T) {
	svc, fake := newInputsService(t)
	payload, err := svc.operation("/plan", jsonBody(t, map[string]any{
		"id": "alpha", "port": 12586, "inputs": "host=example.local\n",
	}))
	if err != nil {
		t.Fatalf("/plan: %v", err)
	}
	p, ok := payload.(plan)
	if !ok {
		t.Fatalf("/plan: тип %T", payload)
	}
	wantDoctor := []string{svc.cli, "doctor", "alpha", "--set", "alpha.port=12586",
		"--set", "alpha.host=example.local", "--json"}
	if got := lastCall(fake, "doctor"); !slices.Equal(got, wantDoctor) {
		t.Errorf("argv doctor = %v, ожидалось %v", got, wantDoctor)
	}
	if p.Inputs["host"] != "example.local" {
		t.Errorf("plan.inputs = %v", p.Inputs)
	}
	if got := marshalText(t, p); got != `{"revision":`+marshalNumber(p.Revision)+`,"id":"alpha","port":12586,"warnings":[]}` {
		t.Errorf("plan JSON = %s (inputs не должны попадать в ответ)", got)
	}

	type spawn struct {
		name   string
		port   int
		inputs map[string]string
	}
	var spawns []spawn
	svc.goInstall = func(name string, port int, inputs map[string]string) {
		spawns = append(spawns, spawn{name, port, inputs})
	}
	if _, err := svc.operation("/install", installBody(p, nil)); err != nil {
		t.Fatalf("/install: %v", err)
	}
	if len(spawns) != 1 || spawns[0].name != "alpha" || spawns[0].port != 12586 || spawns[0].inputs["host"] != "example.local" {
		t.Fatalf("goInstall = %+v", spawns)
	}

	fake.ssOut = "LISTEN 0 1 0.0.0.0:12586 0.0.0.0:*\n"
	fake.statusOut = `{"apps": [{"id": "alpha", "state": "running", "health": "healthy", "setup": "done", "port": 12586}]}`
	svc.installInputs("alpha", 12586, map[string]string{"host": "example.local"})
	wantInstall := []string{svc.cli, "install", "alpha", "--exposure", "lan",
		"--set", "alpha.port=12586", "--set", "alpha.host=example.local", "--json", "--yes"}
	if got := lastCall(fake, "install"); !slices.Equal(got, wantInstall) {
		t.Errorf("argv install = %v, ожидалось %v", got, wantInstall)
	}
}

func marshalNumber(v uint64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
