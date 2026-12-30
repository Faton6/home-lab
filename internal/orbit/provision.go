// provision.go — выдача и удаление профиля VLESS Manager по нику.
//
// На VPN-сервере стоит forced-command обёртка orbit-provision-ssh: она
// принимает только строки «provision NAME» и «deprovision NAME» (имя по
// regex ника) и вызывает orbit-vless-provision.py (create-pc + create-mobile
// + строка proxy_users в panel.db + экспорт каталога). Orbit зовёт её по SSH
// при создании пользователя одним ником и при его удалении — профиль
// VLESS Manager и учётка Orbit создаются и удаляются вместе (1:1).
package orbit

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

const (
	// ProvisionTimeout — предел одной операции (create-pc, create-mobile,
	// пересборка xray-reality, экспорт каталога).
	ProvisionTimeout = 240 * time.Second

	msgNick               = "Недопустимое имя: латиница, цифры, точка, дефис, подчёркивание (до 48 символов, первая — буква или цифра)"
	msgTrustedUnavailable = "Каталог VPN недоступен. Обновите его и повторите попытку."
	msgProfileTaken       = "Профиль с этим ником уже занят"
)

// nickRe — то же выражение, что в create_vless_config /
// create_mobile_vless_config и в orbit-provision-ssh.
var nickRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,47}$`)

// ProfileProvisioner — создание/удаление профиля VLESS Manager по нику.
type ProfileProvisioner interface {
	Provision(ctx context.Context, name string) (ref string, err error)
	Deprovision(ctx context.Context, name string) error
}

// ProvisionConfig — параметры SSH-вызова orbit-provision-ssh.
type ProvisionConfig struct {
	Host       string        // ORBIT_VLESS_HOST; пусто — провижининг не настроен
	Port       string        // ORBIT_VLESS_PORT (по умолчанию 22)
	User       string        // ORBIT_VLESS_USER (по умолчанию root)
	KeyPath    string        // ORBIT_VLESS_KEY (по умолчанию /etc/orbit/vless_key)
	KnownHosts string        // ORBIT_VLESS_KNOWN_HOSTS (по умолчанию /etc/orbit/vless_known_hosts)
	Timeout    time.Duration // 0 → ProvisionTimeout
	SSH        string        // путь к ssh (в тестах подменяется)
}

// Provisioner — ProfileProvisioner поверх ssh (BatchMode, ключ только из
// файла, StrictHostKeyChecking=yes с отдельным known_hosts).
type Provisioner struct{ cfg ProvisionConfig }

// NewProvisioner нормализует умолчания ProvisionConfig.
func NewProvisioner(cfg ProvisionConfig) *Provisioner {
	if cfg.Port == "" {
		cfg.Port = "22"
	}
	if cfg.User == "" {
		cfg.User = "root"
	}
	if cfg.KeyPath == "" {
		cfg.KeyPath = "/etc/orbit/vless_key"
	}
	if cfg.KnownHosts == "" {
		cfg.KnownHosts = "/etc/orbit/vless_known_hosts"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = ProvisionTimeout
	}
	if cfg.SSH == "" {
		cfg.SSH = "ssh"
	}
	return &Provisioner{cfg: cfg}
}

// Enabled — задан ли хост VPN-сервера.
func (p *Provisioner) Enabled() bool { return p != nil && p.cfg.Host != "" }

type provisionReply struct {
	OK    bool   `json:"ok"`
	Ref   string `json:"ref"`
	Error string `json:"error"`
}

// call запускает «ssh … user@host <command>» и разбирает JSON-ответ скрипта
// (последняя строка вывода).
func (p *Provisioner) call(ctx context.Context, command string) (provisionReply, error) {
	var reply provisionReply
	ctx, cancel := context.WithTimeout(ctx, p.cfg.Timeout)
	defer cancel()
	args := []string{
		"-F", "/dev/null",
		"-T",
		"-i", p.cfg.KeyPath,
		"-p", p.cfg.Port,
		"-o", "IdentitiesOnly=yes",
		"-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=yes",
		"-o", "UserKnownHostsFile=" + p.cfg.KnownHosts,
		"-o", "GlobalKnownHostsFile=/dev/null",
		"-o", "ConnectTimeout=10",
		p.cfg.User + "@" + p.cfg.Host,
		command,
	}
	out, err := exec.CommandContext(ctx, p.cfg.SSH, args...).CombinedOutput()
	text := strings.TrimSpace(string(out))
	if idx := strings.LastIndexByte(text, '\n'); idx >= 0 {
		text = strings.TrimSpace(text[idx+1:])
	}
	if jsonErr := json.Unmarshal([]byte(text), &reply); jsonErr != nil {
		if err != nil {
			return reply, err
		}
		return reply, fmt.Errorf("неожиданный ответ: %s", text)
	}
	if !reply.OK {
		detail := reply.Error
		if detail == "" {
			detail = "ошибка provisioning"
		}
		return reply, errors.New(detail)
	}
	return reply, nil
}

// Provision создаёт профиль VLESS Manager с ником name (идемпотентно: если
// профиль уже есть, скрипт возвращает его ref) и отдаёт ref каталога.
func (p *Provisioner) Provision(ctx context.Context, name string) (string, error) {
	if !nickRe.MatchString(name) {
		return "", errors.New(msgNick)
	}
	reply, err := p.call(ctx, "provision "+name)
	if err != nil {
		return "", err
	}
	if !trustedRefRe.MatchString(reply.Ref) {
		return "", fmt.Errorf("некорректный ref профиля: %q", reply.Ref)
	}
	return reply.Ref, nil
}

// Deprovision удаляет профиль VLESS Manager (PC VLESS, REALITY, Hysteria2,
// записи каталога) на VPN-сервере.
func (p *Provisioner) Deprovision(ctx context.Context, name string) error {
	if !nickRe.MatchString(name) {
		return errors.New(msgNick)
	}
	_, err := p.call(ctx, "deprovision "+name)
	return err
}

// createUserByNick — action=user с одним ником (uid=0, без trusted_ref/data):
// свободный профиль каталога с тем же именем привязывается, иначе профиль
// создаётся через Provisioner и привязывается после обновления каталога.
func (a *App) createUserByNick(ctx context.Context, name string) error {
	if !nickRe.MatchString(name) {
		return &HTTPError{Status: http.StatusBadRequest, Detail: msgNick}
	}
	if a.provision == nil {
		// Провижининг не настроен — прежнее поведение linkUserTx: подбор
		// свободного профиля по имени из каталога или 400.
		return a.store.WithTx(ctx, func(conn *sql.Conn) error {
			return a.trusted.linkUserTx(ctx, conn, 0, name, "", "")
		})
	}
	var ref string
	err := a.store.ReadTx(ctx, func(conn *sql.Conn) error {
		taken, err := rowExists(ctx, conn, "SELECT 1 FROM users WHERE name=?", name)
		if err != nil {
			return err
		}
		if taken {
			return &HTTPError{Status: http.StatusBadRequest, Detail: msgUnique}
		}
		info, accounts, err := a.trusted.readTx(ctx, conn)
		if err != nil {
			return err
		}
		if !info.Available {
			return &HTTPError{Status: http.StatusServiceUnavailable, Detail: msgTrustedUnavailable}
		}
		var matches []string
		for key, account := range accounts {
			if strings.ToLower(account.Name) == strings.ToLower(name) {
				matches = append(matches, key)
			}
		}
		if len(matches) == 1 {
			used, err := rowExists(ctx, conn, "SELECT 1 FROM trusted_links WHERE ref=?", matches[0])
			if err != nil {
				return err
			}
			if used {
				return &HTTPError{Status: http.StatusConflict, Detail: msgProfileTaken}
			}
			ref = matches[0]
		}
		return nil
	})
	if err != nil {
		return err
	}
	if ref == "" {
		created, err := a.provision.Provision(ctx, name)
		if err != nil {
			return &HTTPError{Status: http.StatusBadGateway, Detail: "Не удалось создать профиль VPN: " + err.Error()}
		}
		ref = created
		// Снимок каталога после экспорта на VPN-сервере: linkUserTx ниже
		// требует, чтобы ref уже был в каталоге. Ошибку Refresh не прерываем —
		// requireAccountTx отдаст 503, если снимок не обновился.
		a.trusted.Refresh(a.store)
	}
	return a.store.WithTx(ctx, func(conn *sql.Conn) error {
		return a.trusted.linkUserTx(ctx, conn, 0, name, ref, "")
	})
}

// deprovisionUser — перед удалением пользователя удалить его профиль
// VLESS Manager: имя профиля берётся из каталога по trusted_links (если
// каталог профиль не знает — имя пользователя). Без привязки (ручной выход)
// ничего не делает.
func (a *App) deprovisionUser(ctx context.Context, uid int) error {
	var profileName string
	err := a.store.ReadTx(ctx, func(conn *sql.Conn) error {
		var ref string
		err := conn.QueryRowContext(ctx, "SELECT ref FROM trusted_links WHERE uid=?", uid).Scan(&ref)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		_, accounts, err := a.trusted.readTx(ctx, conn)
		if err != nil {
			return err
		}
		if account, ok := accounts[ref]; ok && account.Name != "" {
			profileName = account.Name
			return nil
		}
		return conn.QueryRowContext(ctx, "SELECT name FROM users WHERE id=?", uid).Scan(&profileName)
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil // пользователя нет — обработчик вернёт 404
		}
		return err
	}
	if profileName == "" {
		return nil
	}
	if err := a.provision.Deprovision(ctx, profileName); err != nil {
		return &HTTPError{Status: http.StatusBadGateway, Detail: "Не удалось удалить профиль VPN: " + err.Error()}
	}
	// Каталог после deprovision: профиль исчез из снимка — сбрасываем
	// привязку в выдаче /api (trusted_links удалит каскад при DELETE users).
	a.trusted.Refresh(a.store)
	return nil
}
