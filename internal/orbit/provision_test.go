package orbit_test

// Провижининг профиля VLESS Manager по нику: action=user с одним ником
// (trusted_ref/data пусты) создаёт пользователя Orbit и профиль с тем же
// ником (свободный профиль каталога переиспользуется, иначе — Provisioner);
// remove-user удаляет профиль через Deprovision. Provisioner проверяется на
// подставном ssh-скрипте.

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Faton6/home-lab/internal/orbit"
)

const nickDetail = "Недопустимое имя: латиница, цифры, точка, дефис, подчёркивание (до 48 символов, первая — буква или цифра)"

type fakeProvisioner struct {
	ref           string
	err           error
	after         func()
	provisioned   []string
	deprovisioned []string
}

func (f *fakeProvisioner) Provision(_ context.Context, name string) (string, error) {
	f.provisioned = append(f.provisioned, name)
	if f.err != nil {
		return "", f.err
	}
	if f.after != nil {
		f.after()
	}
	return f.ref, nil
}

func (f *fakeProvisioner) Deprovision(_ context.Context, name string) error {
	f.deprovisioned = append(f.deprovisioned, name)
	return f.err
}

func TestAppCreateUserByNick(t *testing.T) {
	var env *appEnv
	fake := &fakeProvisioner{ref: refHex()}
	fake.after = func() {
		acc := accountMap()
		acc["name"] = "neo"
		acc["ref"] = fake.ref
		if !env.publish([]map[string]any{env.user, acc}, 3) {
			t.Fatal("publish каталога после провижининга не удался")
		}
	}
	env = newAppEnv(t, func(cfg *orbit.AppConfig) { cfg.Provision = fake })

	// Ник без профиля в каталоге → Provision, обновление каталога, привязка.
	status, body := env.post(t, map[string]any{"action": "user", "name": "neo"})
	if status != http.StatusOK || body["ok"] != true {
		t.Fatalf("user name-only: %d %v", status, body)
	}
	if len(fake.provisioned) != 1 || fake.provisioned[0] != "neo" {
		t.Fatalf("provisioned = %v, ожидалось [neo]", fake.provisioned)
	}
	d := env.dashboard(t)
	users := listField(t, d, "users")
	if len(users) != 1 {
		t.Fatalf("users = %d, ожидался 1", len(users))
	}
	u := users[0].(map[string]any)
	if u["name"] != "neo" || u["trusted_ref"] != fake.ref || u["trusted_name"] != "neo" {
		t.Errorf("user = %v", u)
	}
	uid := intField(t, u, "id")
	if links := env.linkRefs(); links[uid] != fake.ref {
		t.Errorf("trusted_links[%d] = %q, ожидалось %q", uid, links[uid], fake.ref)
	}
	assigned := map[string]any{}
	for _, item := range listField(t, objectField(t, d, "trusted"), "accounts") {
		a := item.(map[string]any)
		assigned[a["ref"].(string)] = a["uid"]
	}
	if assigned[fake.ref] == nil {
		t.Errorf("профиль %s без uid: %v", fake.ref, assigned)
	}

	// Имя занято → 400, Provision не вызывается.
	status, body = env.post(t, map[string]any{"action": "user", "name": "neo"})
	assertStatusDetail(t, status, body, 400, "Проверьте уникальность имени и наличие пользователя")
	if len(fake.provisioned) != 1 {
		t.Errorf("provisioned после занятого имени = %v", fake.provisioned)
	}

	// Плохой ник → 400 до провижининга.
	for _, bad := range []string{"bad name", "-neo", "neo/1", "я", strings.Repeat("a", 49)} {
		status, body = env.post(t, map[string]any{"action": "user", "name": bad})
		assertStatusDetail(t, status, body, 400, nickDetail)
	}
	if len(fake.provisioned) != 1 {
		t.Errorf("provisioned после плохих ников = %v", fake.provisioned)
	}

	// Свободный профиль с тем же именем (casefold) переиспользуется.
	status, body = env.post(t, map[string]any{"action": "user", "name": "test"})
	if status != http.StatusOK || body["ok"] != true {
		t.Fatalf("user свободный профиль: %d %v", status, body)
	}
	if len(fake.provisioned) != 1 {
		t.Errorf("provision вызван для свободного профиля: %v", fake.provisioned)
	}
	d = env.dashboard(t)
	found := findUser(t, d, "test")
	if found["trusted_ref"] != env.user["ref"] || found["trusted_name"] != "Test" {
		t.Errorf("user test = %v", found)
	}

	// Профиль с тем же ником уже занят другой подпиской → 409.
	status, body = env.post(t, map[string]any{"action": "user", "name": "Test"})
	assertStatusDetail(t, status, body, 409, "Профиль с этим ником уже занят")

	// remove-user → Deprovision по имени профиля, затем пользователь удалён.
	status, body = env.post(t, map[string]any{"action": "remove-user", "uid": uid})
	if status != http.StatusOK || body["ok"] != true {
		t.Fatalf("remove-user: %d %v", status, body)
	}
	if len(fake.deprovisioned) != 1 || fake.deprovisioned[0] != "neo" {
		t.Errorf("deprovisioned = %v, ожидалось [neo]", fake.deprovisioned)
	}
	if rows := env.users(); len(rows) != 1 || rows[0].Name != "test" {
		t.Errorf("users после удаления = %+v", rows)
	}

	// Ручной выход (data) — без привязки, Deprovision не вызывается.
	status, body = env.post(t, map[string]any{"action": "user", "name": "Manual", "data": env.user["home"]})
	if status != http.StatusOK {
		t.Fatalf("manual user: %d %v", status, body)
	}
	manual := findUser(t, env.dashboard(t), "Manual")
	status, body = env.post(t, map[string]any{"action": "remove-user", "uid": intField(t, manual, "id")})
	if status != http.StatusOK {
		t.Fatalf("remove manual: %d %v", status, body)
	}
	if len(fake.deprovisioned) != 1 {
		t.Errorf("deprovision вызван для ручного выхода: %v", fake.deprovisioned)
	}
}

func TestAppCreateUserByNickProvisionError(t *testing.T) {
	fake := &fakeProvisioner{err: errors.New("ssh: connect to host: connection refused")}
	env := newAppEnv(t, func(cfg *orbit.AppConfig) { cfg.Provision = fake })
	status, body := env.post(t, map[string]any{"action": "user", "name": "ghost"})
	if status != http.StatusBadGateway {
		t.Fatalf("status = %d %v, ожидалось 502", status, body)
	}
	detail, _ := body["detail"].(string)
	if !strings.HasPrefix(detail, "Не удалось создать профиль VPN: ") {
		t.Errorf("detail = %q", detail)
	}
	if len(env.users()) != 0 {
		t.Error("пользователь создан после ошибки провижининга")
	}
	// Ошибка Deprovision → 502, пользователь остаётся.
	fake2 := &fakeProvisioner{err: errors.New("ssh timeout")}
	env2 := newAppEnv(t, func(cfg *orbit.AppConfig) { cfg.Provision = fake2 })
	status, body = env2.post(t, map[string]any{"action": "user", "trusted_ref": env2.user["ref"]})
	if status != http.StatusOK {
		t.Fatalf("user trusted_ref: %d %v", status, body)
	}
	uid := env2.users()[0].ID
	status, body = env2.post(t, map[string]any{"action": "remove-user", "uid": uid})
	if status != http.StatusBadGateway {
		t.Fatalf("remove-user при сбое deprovision = %d %v, ожидалось 502", status, body)
	}
	if len(env2.users()) != 1 {
		t.Error("пользователь удалён несмотря на ошибку deprovision")
	}
}

func TestProvisionerSSHCall(t *testing.T) {
	dir := t.TempDir()
	writeScript := func(name, body string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatalf("write script: %v", err)
		}
		return p
	}
	wantRef := refHex()
	okScript := writeScript("ssh-ok", "echo '{\"ok\":true,\"name\":\"neo\",\"ref\":\""+wantRef+"\"}'\n")
	p := orbit.NewProvisioner(orbit.ProvisionConfig{
		Host: "vpn.example", Port: "2424", KeyPath: filepath.Join(dir, "key"),
		KnownHosts: filepath.Join(dir, "known_hosts"), SSH: okScript,
	})
	ref, err := p.Provision(context.Background(), "neo")
	if err != nil || ref != wantRef {
		t.Fatalf("Provision = (%q, %v), ожидалось (%q, nil)", ref, err, wantRef)
	}
	if err := p.Deprovision(context.Background(), "neo"); err != nil {
		t.Fatalf("Deprovision: %v", err)
	}
	if _, err := p.Provision(context.Background(), "bad name"); err == nil {
		t.Error("Provision с плохим ником не вернул ошибку")
	}
	if err := p.Deprovision(context.Background(), "bad name"); err == nil {
		t.Error("Deprovision с плохим именем не вернул ошибку")
	}

	badScript := writeScript("ssh-bad", "echo '{\"ok\":false,\"error\":\"Недопустимое имя\"}'\nexit 2\n")
	p2 := orbit.NewProvisioner(orbit.ProvisionConfig{Host: "vpn.example", SSH: badScript})
	if _, err := p2.Provision(context.Background(), "neo"); err == nil || err.Error() != "Недопустимое имя" {
		t.Fatalf("ошибка скрипта = %v", err)
	}
}
