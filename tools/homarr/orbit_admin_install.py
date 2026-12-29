"""Orbit admin в Homarr на доске «home»: штатный iframe-виджет -> панель orbit-ui (7577).

Нативный Custom Widget v2 «Orbit · Управление» убран (его Mantine Select в
рантайме виджетов Homarr прозрачен и не выбирает значение), отдельная доска
orbit упразднена. Управление Orbit — обычный iframe-виджет Homarr на панель
подкоманды orbit-ui (http://192.168.1.100:7577); ей нужен allow-modals
(<dialog>.showModal()). Скрипт идемпотентен: ставит iframe на home (если его
нет — в конец доски, Base 12x8, Mobile 3x8), убирает осиротевшие customApi-
элементы (их определение удалено) и определение «Orbit · Управление».
"""

import sys

sys.path.insert(0, "/tmp/homarr_tools")
import homarr_widgets as hw  # noqa: E402

BOARD = "home"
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


defs = {w["id"]: w["name"] for w in hw.unwrap(hw.call("customWidget.list")[1])}
board = rpc("board.getBoardByName", {"name": BOARD})
for item in list(board["items"]):
    if item["kind"] == "customApi" and (item.get("options") or {}).get("definitionId") not in defs:
        rpc("board.deleteItem", {"boardId": board["id"], "itemId": item["id"]}, True)
        print("deleted orphan item:", item["id"])
for wid, name in list(defs.items()):
    if name == "Orbit · Управление":
        rpc("customWidget.delete", {"id": wid}, True)
        print("deleted definition:", wid)

board = rpc("board.getBoardByName", {"name": BOARD})
existing = next(
    (i for i in board["items"] if i["kind"] == "iframe" and (i.get("options") or {}).get("embedUrl") == FRAME), None
)
if existing:
    print("iframe exists on", BOARD, ":", existing["id"])
    raise SystemExit(0)

item_id = rpc(
    "board.addItem",
    {"boardId": board["id"], "kind": "iframe", "options": OPTIONS, "integrationIds": [],
     "size": {"width": 12, "height": 8}},
    True,
)["itemId"]
print("added iframe:", item_id)
board = rpc("board.getBoardByName", {"name": BOARD})
for layout in board["layouts"]:
    cols = layout["columnCount"]
    rows = [next(a for a in i["layouts"] if a["layoutId"] == layout["id"]) for i in board["items"] if i["id"] != item_id]
    bottom = max([r["yOffset"] + r["height"] for r in rows] or [0])
    rpc("board.updateItemLayout", {"boardId": board["id"], "itemId": item_id, "layoutId": layout["id"],
                                   "xOffset": 0, "yOffset": bottom, "width": cols, "height": 8}, True)
    print("layout", layout["name"], cols, "y", bottom)
final = rpc("board.getBoardByName", {"name": BOARD})
print(BOARD, "iframes:", [(i["id"], i["options"].get("embedUrl"), i["options"].get("allowModals"))
                          for i in final["items"] if i["kind"] == "iframe"])
