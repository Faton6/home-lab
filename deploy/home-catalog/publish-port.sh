#!/bin/bash
# publish-port.sh <app> <port> — публикация порта хоста для compose-приложения
# из /media/debian/service_disk/homeapp. Запускается root'ом через `sudo -n`
# из home-catalog (sudoers: /etc/sudoers.d/home-catalog). Приложение — только
# navidrome (внутренний порт 4533): в его блок compose дописывается
# ports: 192.168.1.100:<port>:4533, затем контейнер пересоздаётся.
# Бэкап compose — /var/lib/self-host/compose-backup-*.yml.
set -euo pipefail

APP="${1:-}"
PORT="${2:-}"
DIR=/media/debian/service_disk/homeapp
FILE="$DIR/docker-compose.yml"
LAN_IP=192.168.1.100
BACKUP_DIR=/var/lib/self-host

case "$APP" in
  navidrome) SERVICE=navidrome; TARGET=4533 ;;
  *) echo "Неизвестное приложение." >&2; exit 2 ;;
esac

[[ "$PORT" =~ ^[0-9]+$ ]] || { echo "Порт должен быть числом." >&2; exit 2; }
[ "$PORT" -ge 1024 ] && [ "$PORT" -le 65535 ] || { echo "Укажите порт от 1024 до 65535." >&2; exit 2; }
[ -f "$FILE" ] || { echo "Нет compose-файла $FILE." >&2; exit 2; }

mkdir -p "$BACKUP_DIR"
cp -p "$FILE" "$BACKUP_DIR/compose-backup-$(date +%Y%m%d-%H%M%S).yml"

python3 - "$FILE" "$SERVICE" "$LAN_IP" "$PORT" "$TARGET" <<'PY'
import sys

path, service, ip, port, target = sys.argv[1:6]
with open(path, encoding="utf-8") as handle:
    lines = handle.read().split("\n")

start = None
for index, line in enumerate(lines):
    if line == "  " + service + ":":
        start = index
        break
if start is None:
    sys.exit("Служба " + service + " не найдена в compose-файле.")

end = len(lines)
for index in range(start + 1, len(lines)):
    if lines[index] and not lines[index].startswith("    "):
        end = index
        break

block = lines[start:end]
mapping = '      - "%s:%s:%s"' % (ip, port, target)
ports = [i for i, line in enumerate(block) if line.strip() == "ports:"]
if ports:
    i = ports[0]
    items = []
    j = i + 1
    while j < len(block) and block[j].strip().startswith("- "):
        items.append(j)
        j += 1
    if items:
        block[items[0]] = mapping
        for extra in reversed(items[1:]):
            del block[extra]
    else:
        block.insert(i + 1, mapping)
else:
    expose = [i for i, line in enumerate(block) if line.strip() == "expose:"]
    if expose:
        block[expose[0]:expose[0]] = ["    ports:", mapping]
    else:
        block.extend(["    ports:", mapping])

lines[start:end] = block
with open(path, "w", encoding="utf-8") as handle:
    handle.write("\n".join(lines))
print("compose обновлён")
PY

cd "$DIR"
docker compose -f docker-compose.yml up -d --no-deps "$SERVICE" 2>&1 | tail -3
echo "Порт $PORT опубликован для $APP."
