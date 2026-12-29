package catalog

import (
	"errors"
	"slices"
	"testing"
)

// newPublishService — сервис с каталогом, где navidrome установлен внешним
// контейнером без опубликованного порта (docker ps: 4533/tcp).
func newPublishService(t *testing.T, dockerOut string) (*Service, *fakeRun) {
	t.Helper()
	fake := newFakeRun()
	fake.appsJSON = `{"apps": [{"id": "navidrome", "name": "Navidrome", "category": "Media", "port": 4533, "inputs": []}]}`
	fake.ssOut = ""
	fake.statusOut = `{"apps": []}`
	fake.dockerOut = dockerOut
	svc, err := New(Config{Run: fake, Home: t.TempDir()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	svc.bindPort = func(int) error { return nil }
	return svc, fake
}

// TestPublishPort — /publish для navidrome без порта: sudo -n хелпер с
// аргументами, ответ {id, port}.
func TestPublishPort(t *testing.T) {
	svc, fake := newPublishService(t, "navidrome\trunning\t4533/tcp\n")
	res, err := svc.operation("/publish", jsonBody(t, map[string]any{"id": "navidrome", "port": 4533}))
	if err != nil {
		t.Fatalf("/publish: %v", err)
	}
	if got := marshalText(t, res); got != `{"id":"navidrome","port":4533}` {
		t.Errorf("/publish = %s", got)
	}
	want := []string{sudoCLI, "-n", publishHelper, "navidrome", "4533"}
	if got := lastCall(fake, "-n"); !slices.Equal(got, want) {
		t.Errorf("argv sudo = %v, ожидалось %v", got, want)
	}
}

// TestPublishRejections — 409-тексты валидации /publish.
func TestPublishRejections(t *testing.T) {
	cases := []struct {
		name   string
		body   map[string]any
		docker string
		bind   bool
		sudo   func(*fakeRun)
		want   string
	}{
		{"не строка", map[string]any{"id": 5, "port": 4533}, "navidrome\trunning\t4533/tcp\n", true, nil, "Приложение не найдено."},
		{"не из publishable", map[string]any{"id": "ntfy", "port": 4533}, "navidrome\trunning\t4533/tcp\n", true, nil, "Для приложения нельзя опубликовать порт."},
		{"порт мал", map[string]any{"id": "navidrome", "port": 80}, "navidrome\trunning\t4533/tcp\n", true, nil, "Укажите порт от 1024 до 65535."},
		{"порт велик", map[string]any{"id": "navidrome", "port": 70000}, "navidrome\trunning\t4533/tcp\n", true, nil, "Укажите порт от 1024 до 65535."},
		{"не установлен", map[string]any{"id": "navidrome", "port": 4533}, "other\trunning\t\n", true, nil, "Приложение не установлено."},
		{"уже с портом", map[string]any{"id": "navidrome", "port": 4533}, "navidrome\trunning\t0.0.0.0:4533->4533/tcp\n", true, nil, "Порт уже опубликован."},
		{"порт занят", map[string]any{"id": "navidrome", "port": 4533}, "navidrome\trunning\t4533/tcp\n", false, nil, "Порт 4533 занят. Выберите другой."},
		{"ошибка хелпера", map[string]any{"id": "navidrome", "port": 4533}, "navidrome\trunning\t4533/tcp\n", true, func(f *fakeRun) {
			f.sudoExit = 1
			f.sudoErr = "compose упал"
		}, "compose упал"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, fake := newPublishService(t, tc.docker)
			if !tc.bind {
				svc.bindPort = func(int) error { return errors.New("bind: address already in use") }
			}
			if tc.sudo != nil {
				tc.sudo(fake)
			}
			_, err := svc.operation("/publish", jsonBody(t, tc.body))
			if msg := rejectedMessage(t, err); msg != tc.want {
				t.Errorf("/publish(%v): %q, ожидалось %q", tc.body, msg, tc.want)
			}
		})
	}
}

// TestPublishBlockedWhileInstalling — во время установки /publish → 409.
func TestPublishBlockedWhileInstalling(t *testing.T) {
	svc, _ := newPublishService(t, "navidrome\trunning\t4533/tcp\n")
	svc.running = true
	_, err := svc.operation("/publish", jsonBody(t, map[string]any{"id": "navidrome", "port": 4533}))
	if msg := rejectedMessage(t, err); msg != "Дождитесь завершения текущей установки." {
		t.Errorf("pending install: %q", msg)
	}
}
