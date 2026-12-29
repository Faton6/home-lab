"""Orbit admin на доске Homarr «orbit»: штатный iframe-виджет -> панель orbit-ui (7577).

Нативный Custom Widget v2 «Orbit · Управление» убран: в рантайме виджетов
Homarr выпадающий список Mantine Select прозрачен (withinPortal=false, фон
не задан) и не выбирает значение — в «Новый пользователь» нельзя выбрать
профиль. Управление Orbit теперь — обычный iframe-виджет Homarr (штатный
код, переживает обновления Homarr) на панель подкоманды orbit-ui
(http://192.168.1.100:7577); ей нужен allow-modals (<dialog>.showModal()).
Скрипт идемпотентен: убирает с доски orbit customApi-виджеты и гарантирует
iframe на 7577 (Base 12x8, Mobile 3x8).
"""

import sys

sys.path.insert(0, "/tmp/homarr_tools")
import homarr_widgets as hw  # noqa: E402

FRAME = "http://192.168.1.100:7577"
OPTIONS = {
    "embedUrl": FRAME,
    "allowFullScreen": False,
    "allowScrolling": True,
    "allowPayment": False,
    "allowAutoPlay": False,
    "allowMicrophone": False,
    "allowCamera": False,
    "allowGeolocation": False,
    "allowModals": True,
}

hw.login()


def rpc(name, payload=None, write=False):
    code, result = hw.call(name, payload, "POST" if write else "GET")
    if code != 200:
        raise SystemExit(f"{name} HTTP {code}: {str(result)[:200]}")
    return result[0]["result"]["data"]["json"]


board = rpc("board.getBoardByName", {"name": "orbit"})
print("items:", [(i["id"], i["kind"]) for i in board["items"]])
for item in list(board["items"]):
    if item["kind"] == "customApi":
        rpc("board.deleteItem", {"boardId": board["id"], "itemId": item["id"]}, True)
        print("deleted widget item:", item["id"])

board = rpc("board.getBoardByName", {"name": "orbit"})
existing = next(
    (i for i in board["items"] if i["kind"] == "iframe" and (i.get("options") or {}).get("embedUrl") == FRAME), None
)
if existing:
    print("iframe exists:", existing["id"])
    raise SystemExit(0)

item_id = rpc(
    "board.addItem",
    {"boardId": board["id"], "kind": "iframe", "options": OPTIONS, "integrationIds": [],
     "size": {"width": 12, "height": 8}},
    True,
)["itemId"]
print("added iframe:", item_id)
board = rpc("board.getBoardByName", {"name": "orbit"})
for layout in board["layouts"]:
    cols = layout["columnCount"]
    rpc("board.updateItemLayout", {"boardId": board["id"], "itemId": item_id, "layoutId": layout["id"],
                                   "xOffset": 0, "yOffset": 0, "width": cols, "height": 8}, True)
    print("layout", layout["name"], cols)
final = rpc("board.getBoardByName", {"name": "orbit"})
print("orbit board items:", [(i["kind"], (i.get("options") or {}).get("embedUrl")) for i in final["items"]])
