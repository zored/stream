import base64
import json
import os
import random
import string
import sys

PROFILE = sys.argv[2] if len(sys.argv) > 2 else "mac"
if PROFILE not in ("mac", "windows"):
    sys.exit(f"unknown profile {PROFILE!r}, want mac or windows")
WINDOWS = PROFILE == "windows"
ALPHABET = string.ascii_letters + string.digits + "_-"
RAINBOW = [0xFF0000, 0xFF8000, 0xFFFF00, 0x00FF00, 0x00FFFF, 0x0000FF, 0x8000FF, 0xFF00FF]
STREAMD = "http://127.0.0.1:47113"
VKCALL = "http://127.0.0.1:47114"
YMUSIC = "http://127.0.0.1:47115"
AI = "http://127.0.0.1:47117"
BRIGHTNESS = "http://127.0.0.1:47118"
SEEK = "http://127.0.0.1:47119"
SCROLL = "http://127.0.0.1:47121"
AGENTS = "http://127.0.0.1:47120"
POWER = "http://127.0.0.1:47122"
HEADPHONES = "http://127.0.0.1:47123"
WIFI = "http://127.0.0.1:47124"
KVM = "http://127.0.0.1:47125"
CALENDAR = "http://127.0.0.1:47126"
INPUT = "http://127.0.0.1:47127"
EMOJI = "http://127.0.0.1:47128"
SWITCH = "http://127.0.0.1:47132"
TIMERS = "http://127.0.0.1:47129"
UNREAD = "http://127.0.0.1:47130"
WEATHER_URL = "http://127.0.0.1:47131"
HOLD_MS = 400
LONG_HOLD_MS = 1500
BOOTSTRAP = os.path.join(os.path.dirname(os.path.abspath(__file__)), "zored_stream", "icons")
HINTS = ("hint_l0", "hint_l1", "hint_l2", "hint_r0", "hint_r1", "hint_r2")
CUSTOM_VARIABLES = {name: "" for name in (
    "volume", "bar_value", "bar_alpha", "bar_mode", "strip_flip", "ctl_brightness", "np_playing", "np_title", "np_artist", "np_track", "np_svg", "np_app", "np_art", "np_glyph", "np_progress", "np_tint", "np_skip", "np_skip_x", "np_fade", "ym_like", "call_mic", "call_cam", "call_peek",
    "ai_strip_svg", "ai_session", "ai_session_reset", "ai_day", "ai_week", "ai_week_reset", "ai_level",
    "ai_model", "ai_effort", "ai_state", "agents_svg", "dictation", "choice_on", "power_svg", "screen_off", "headphones_svg", "wifi_svg", "kvm_led", "cal_card", "cal_browse", "cal_icon", "cal_led", "tile_24", "tile_23", "tile_22", "weather_svg", "unread_svg", "timer_svg", "timer_ring", "input_svg", "emoji_on", "emoji_l", "emoji_r", "emoji_tile", "switch_tile", *HINTS, *(f"choice_{b}" for b in range(1, 9)))
    if not (WINDOWS and name in ("call_cam", "call_peek", "ym_like", "dictation", "power_svg", "screen_off", "headphones_svg", "wifi_svg", "kvm_led", "cal_card", "cal_browse", "cal_icon", "cal_led", "tile_24", "tile_23", "tile_22", "weather_svg", "unread_svg", "timer_svg", "timer_ring", "input_svg", "emoji_on", "emoji_l", "emoji_r", "emoji_tile", "switch_tile", *HINTS))}
BAR_ALPHA = "$(custom:bar_alpha)"
PLAYING = "$(custom:np_playing) == 1"
NO_ART = '$(custom:np_art) == ""'
FADE = '($(custom:np_fade) == "" ? 100 : $(custom:np_fade))'
rng = random.Random()


def nid():
    return "".join(rng.choice(ALPHABET) for _ in range(21))


def v(value):
    return {"value": value, "isExpression": False}


def expr(value):
    return {"value": value, "isExpression": True}


def prop(value):
    return value if isinstance(value, dict) else v(value)


def geometry(enabled=None, opacity=None, x=None, y=None, width=None, height=None, rotation=None):
    return {"enabled": enabled or v(True), "opacity": opacity or v(100), "x": x or v(0), "y": y or v(0),
            "width": width or v(100), "height": height or v(100), "rotation": rotation or v(0)}


def canvas(decoration="none"):
    return {"id": "canvas", "name": "Canvas", "usage": "auto", "type": "canvas",
            "decoration": v(decoration), "showStatusIcons": v("none")}


def box(layer_id, color, **geo):
    return {"id": layer_id, "name": layer_id, "usage": "auto", "type": "box", "pinnedProperties": ["color"],
            **geometry(**geo), "color": prop(color), "cornerRadius": v(0), "borderWidth": v(0), "borderColor": v(0),
            "borderPosition": v("inside")}


def text(layer_id, value, color=0xFFFFFF, fontsize=100, shrink=True, **geo):
    return {"id": layer_id, "name": layer_id, "usage": "auto", "type": "text",
            "pinnedProperties": ["text", "fontsize", "fontsizeAllowShrink", "color", "halign", "valign"],
            **geometry(**geo), "text": prop(value), "color": prop(color), "halign": v("center"), "valign": v("center"),
            "fontsize": v(fontsize), "fontsizeAllowShrink": v(shrink), "font": v("companion-sans"), "weight": v("normal"),
            "styles": v([]), "outlineColor": v(4278190080)}


def image(layer_id, data, fill="fit", **geo):
    return {"id": layer_id, "name": layer_id, "usage": "auto", "type": "image",
            "pinnedProperties": ["base64Image", "halign", "valign"], **geometry(**geo), "base64Image": prop(data),
            "halign": v("center"), "valign": v("center"), "fillMode": v(fill)}


RASTER = 256
ICON_BOX = {"x": v(22), "y": v(22), "width": v(56), "height": v(56)}
GRAY, GREEN, AMBER, RED = "#8E8E93", "#30D158", "#FFD60A", "#FF453A"


def bootstrap(name, color):
    with open(os.path.join(BOOTSTRAP, f"{name}.svg")) as f:
        svg = f.read().replace("currentColor", color).replace('width="16" height="16"', 'width="256" height="256"')
    return "data:image/svg+xml;base64," + base64.b64encode(svg.encode()).decode()


def glow(name, box, blur, strokes):
    _, _, w, h = map(float, box.split())
    ratio = h / w
    with open(os.path.join(BOOTSTRAP, f"{name}.svg")) as f:
        body = f.read()
    body = body[body.index(">") + 1:body.rindex("</svg>")].strip()
    shadows = "".join(f'<g stroke="#000" stroke-width="{w}" stroke-linejoin="round" filter="url(#g)">{body}</g>' for w in strokes)
    svg = (f'<svg xmlns="http://www.w3.org/2000/svg" width="{RASTER}" height="{round(RASTER * ratio)}" viewBox="{box}"><defs><filter id="g" x="-1" y="-1" width="3" height="3">'
           f'<feGaussianBlur stdDeviation="{blur}"/></filter></defs>{shadows}<g fill="#fff">{body}</g></svg>')
    return "data:image/svg+xml;base64," + base64.b64encode(svg.encode()).decode()


def glyph(name):
    return [canvas(), box("box0", 0x000000), image("icon", bootstrap(name, "#fff"), **ICON_BOX)]


def labelled(label, bg=0x000000, fg=0xFFFFFF):
    return [canvas(), box("box0", bg), text("text0", label, fg)]


def action(definition, options):
    return {"type": "action", "id": nid(), "connectionId": "internal", "definitionId": definition,
            "options": {k: x if isinstance(x, dict) else v(x) for k, x in options.items()}, "upgradeIndex": None}


def log(message):
    return action("custom_log", {"message": message})


def sh(command, target=None):
    return action("exec", {"path": command, "cwd": "", "timeout": 2000, "targetVariable": target})


def mediakey(key):
    return post(f"{STREAMD}/key/{key}")


def post(url):
    return sh(f"curl -fsS -m 1 -X POST {url}")


def group(actions):
    return {"type": "action", "id": nid(), "connectionId": "internal", "definitionId": "action_group",
            "options": {"execution_mode": v("sequential")}, "children": {"default": actions}, "upgradeIndex": None}


def brightness(path):
    return [group([sh(f"curl -fsS -m 1 -X POST {BRIGHTNESS}{path}", "ctl_brightness"),
                   action("set_brightness", {"surfaceId": "self", "brightness": expr("$(custom:ctl_brightness)")})])]


def streamd(path):
    return [post(STREAMD + path)]


def vkcall(path):
    return [post(VKCALL + path)]


def ymusic(path):
    return None if WINDOWS else [post(YMUSIC + path)]


def ai(path):
    return [post(f'"{AI}{path}"' if WINDOWS else f"'{AI}{path}'")]


def button(style, down=(), up=(), left=None, right=None, held=None, released=None):
    sets = {"down": list(down), "up": list(up)}
    if held:
        sets[str(HOLD_MS)] = list(held)
    for ms, actions in (released or {}).items():
        sets[str(ms)] = list(actions)
    rotary = left is not None or right is not None
    if rotary:
        sets["rotate_left"] = list(left or [])
        sets["rotate_right"] = list(right or [])
    return {
        "type": "button-layered",
        "options": {"stepProgression": "auto", "stepExpression": "", "rotaryActions": rotary,
                    "canModifyStyleInApis": True, "notes": ""},
        "style": {"layers": style},
        "feedbacks": [],
        "steps": {"0": {"action_sets": sets, "options": {"runWhileHeld": [HOLD_MS] if held else []}}},
        "localVariables": [],
    }


def logged(name, label, bg, fg=0xFFFFFF, rotary=False):
    events = {"down": [log(f"TEST {name} down")], "up": [log(f"TEST {name} up")]}
    if rotary:
        events["left"] = [log(f"TEST {name} left")]
        events["right"] = [log(f"TEST {name} right")]
    return button(labelled(label, bg, fg), **events)


def strip_image(layer_id, var, row, rotation, opacity=None):
    cell_w, cell_h, strip_h = 60, 90, 270
    center_y = strip_h / 2 - cell_h * row
    return image(layer_id, expr(f"$(custom:{var})"), opacity=opacity, rotation=v(rotation),
                 x=v(round((cell_w / 2 - strip_h / 2) / cell_w * 100, 2)), width=v(round(strip_h / cell_w * 100, 2)),
                 y=v(round((center_y - cell_w / 2) / cell_h * 100, 2)), height=v(round(cell_w / cell_h * 100, 2)))


STRIP_FLIP = "($(custom:strip_flip) == 1 ? 1 : 0)"


def flipped_fill(var, row):
    mirrored = f"({row} + {STRIP_FLIP} * {2 - 2 * row})"
    base = f"(2 - {mirrored}) * 100 / 3"
    fill = f"max(0, min(100, ($(custom:{var}) - {base}) * 3))"
    return fill, f"(1 - {STRIP_FLIP}) * (100 - {fill})"


def volume_cell(row):
    fill, fill_y = flipped_fill("bar_value", row)
    progress, progress_y = flipped_fill("np_progress", row)
    visible = expr(BAR_ALPHA)
    hidden = expr(f"100 - {BAR_ALPHA}")
    color = expr(f'$(custom:bar_mode) == "ctl" ? {0x8E8E93} : {0xFFFFFF}')
    return button([
        canvas(),
        box("progress", expr("$(custom:np_tint)"), opacity=hidden, y=expr(progress_y), height=expr(progress)),
        strip_image("np", "np_svg", row, 90, expr(f"(100 - {BAR_ALPHA}) * {FADE} / 100")),
        box("track", 0x000000, opacity=visible),
        box("fill", color, opacity=visible, y=expr(fill_y), height=expr(fill)),
        *(skip_arrows() if row == 2 else ()),
        *emoji_strip("emoji_l", row),
        *knob_hint(f"hint_l{row}"),
    ])


def skip_arrows():
    return [image(f"skip-{name}", glow(name, "-1.5 0 19 16", 1.35, (2,)), "fit",
                  opacity=expr(f"$(custom:np_skip) == {direction} ? 100 : 0"),
                  x=expr("$(custom:np_skip_x)"), y=v(44), width=v(88), height=v(50))
            for name, direction in (("fast-forward-fill", 1), ("rewind-fill", -1))]


def play_pause():
    size = "(80 + $(custom:np_glyph) / 5)"
    return button([
        canvas(),
        box("box0", 0x000000),
        *(image(f"{name}-bare", bootstrap(f"{name}-fill", "#fff"), opacity=expr(f"{NO_ART} && ({PLAYING}) == {shown} ? 100 : 0"),
                x=v(6), y=v(6), width=v(88), height=v(88))
          for name, shown in (("play", "false"), ("pause", "true"))),
        image("cover", expr("$(custom:np_art)"), "crop", opacity=expr(FADE), x=v(6), y=v(6), width=v(88), height=v(88)),
        *(image(name, glow(f"{name}-fill", "-5 -5 26 26", 1.6, (2, 0.65)), "fill",
                opacity=expr(f"{NO_ART} || ({PLAYING}) != {shown} ? 0 : $(custom:np_glyph)"),
                x=expr(f"(100 - {size}) / 2"), y=expr(f"(100 - {size}) / 2"), width=expr(size), height=expr(size))
          for name, shown in (("play", "false"), ("pause", "true"))),
    ], down=streamd("/nowplaying/show"), up=streamd("/nowplaying/tap"), held=ymusic("/like"))


def by_state(var, colors):
    out = "0"
    for state, color in reversed(colors.items()):
        out = f'$(custom:{var}) == "{state}" ? ({color}) : ({out})'
    return expr(out)


def call_actions(var):
    return {"down": vkcall("/mic/down"), "up": vkcall("/mic/up")} if var == "call_mic" else {"down": vkcall("/cam/down")}


CALL_LED = {
    "on": f"$(internal:time_unix) % 4 == 0 ? {0x400000} : {0xFF0000}",
    "off": 0x303030,
    "pending": 0xFFD60A,
    "unknown": f"$(internal:time_unix) % 2 == 0 ? {0xFFD60A} : 0",
}


def call_led(var):
    return button([canvas(), box("box0", by_state(var, CALL_LED))], **call_actions(var))


CALL_OFF = {"mic": "mic-mute", "camera-video": "camera-video-off"}


def call_layers(var, name):
    state = f"$(custom:{var})"
    return [
        canvas(),
        box("box0", expr(f'{state} == "on" ? {int(RED[1:], 16)} : 0')),
        image("on", bootstrap(name, "#fff"), opacity=expr(f'{state} == "on" ? 100 : 0'), **ICON_BOX),
        image("off", bootstrap(CALL_OFF[name], "#fff"), opacity=expr(f'{state} == "off" ? 100 : 0'), **ICON_BOX),
        text("unknown", expr(f'{state} == "pending" ? "…" : "?"'), fontsize=60, color=int(AMBER[1:], 16),
             opacity=expr(f'{state} == "unknown" || {state} == "pending" ? 100 : 0')),
    ]


def call_tile(var, name):
    return button(call_layers(var, name), **call_actions(var))


IN_CALL = '$(custom:call_mic) != "none"'


def mic_tile():
    if WINDOWS:
        return call_tile("call_mic", "mic")
    return button([*call_layers("call_mic", "mic"),
                   image("unread", expr("$(custom:unread_svg)"), enabled=expr('$(custom:tile_22) == "unread"'),
                         x=v(6), y=v(6), width=v(88), height=v(88))],
                  down=[post(UNREAD + "/tile/22/down")], up=[post(UNREAD + "/tile/22/up")])


def cam_tile():
    if WINDOWS:
        return call_tile("call_cam", "camera-video")
    on = expr('$(custom:tile_23) == "weather"')
    return button([*call_layers("call_cam", "camera-video"),
                   box("weather_bg", 0x000000, enabled=on),
                   image("weather", expr("$(custom:weather_svg)"), enabled=on,
                         x=v(6), y=v(6), width=v(88), height=v(88))],
                  down=[post(WEATHER_URL + "/tile/23/press")])


def peek_led():
    return button([canvas(), box("box0", expr(f'{IN_CALL} || $(custom:call_peek) == "1" ? ($(internal:time_unix) % 2 == 0 ? {0x303030} : 0) : 0'))],
                  down=vkcall("/peek/down"), up=vkcall("/peek/up"))


def cal_led():
    return button([canvas(), box("box0", expr(f'{IN_CALL} ? {0xFFFFFF} : $(custom:cal_led)'))],
                  down=[post(CALENDAR + "/button/5/press")])




DIGITS_SVG = ('<svg xmlns="http://www.w3.org/2000/svg" viewBox="6 -74 289 75"><text font-family="JetBrains Mono" '
              'font-size="100" fill="{fill}"', "/text></svg>")


def b64(value):
    return base64.b64encode(value.encode()).decode()


def lookup(table, var):
    return f'substr("{"".join(map(b64, table))}", {var} * 4, {var} * 4 + 4)'


def digits_image(fill, first, second):
    head, tail = DIGITS_SVG
    head = head.format(fill=fill)
    head += " " * (-(len(head) + 1) % 3) + ">"
    return expr(f'concat("data:image/svg+xml;base64,{b64(head)}", {first}, {second}, "{b64(tail)}")')


def time_image():
    return digits_image("#fff", lookup([f"{h:02d}:" for h in range(24)], "$(internal:time_h)"),
                        lookup([f"{m:02d}<" for m in range(60)], "$(internal:time_m)"))


def date_image():
    return digits_image(GRAY, lookup([f"{d:02d}." for d in range(32)], "$(internal:date_d)"),
                        lookup([f"{m:02d}<" for m in range(13)], "$(internal:date_m)"))


def clock():
    if WINDOWS:
        return button([canvas(), box("box0", 0x000000),
                       image("time", time_image(), x=v(6), y=v(6), width=v(88), height=v(58)),
                       image("date", date_image(), x=v(6), y=v(74), width=v(88), height=v(17))])
    ring = '$(custom:timer_ring) == 1 && $(internal:time_unix) % 2 == 0'
    return button([canvas(), box("box0", expr(f"{ring} ? {0xFFFFFF} : 0")),
                   image("time", time_image(), opacity=expr(f"{ring} ? 0 : 100"), x=v(6),
                         y=v(6), width=v(88), height=v(58)),
                   image("timer", expr("$(custom:timer_svg)"), x=v(6), y=v(70), width=v(88), height=v(24))],
                  down=[post(TIMERS + "/timer/down")], up=[post(TIMERS + "/timer/up")])


CAL = '$(custom:tile_24) == "cal"'


def day_tile():
    idle = expr(f"{CAL} && $(custom:cal_browse) != 1")
    return button([canvas(), box("box0", 0x000000),
                   image("card", expr("$(custom:cal_card)"), enabled=idle, x=v(6), y=v(6), width=v(88), height=v(88)),
                   image("act", expr("$(custom:cal_icon)"), enabled=expr(f"{CAL} && $(custom:cal_browse) == 1"),
                         x=v(6), y=v(6), width=v(88), height=v(88)),
                   image("hangup", bootstrap("telephone-x", RED), enabled=expr('$(custom:tile_24) == "call"'),
                         **ICON_BOX)],
                  down=[post(CALENDAR + "/tile/24/press")])


def ai_switch():
    return button(glyph("robot"), down=ai("/ai/down"), up=ai("/ai/up"), left=ai("/ai/turn?d=-1"), right=ai("/ai/turn?d=1"),
                  held=None if WINDOWS else ai("/ai/hold"))


def ai_strip(row):
    return button([canvas(), box("box0", 0x000000),
                   image("strip", expr("$(custom:ai_strip_svg)"), "fill", y=v(-100 * row), height=v(300)),
                   *emoji_strip("emoji_r", row), *knob_hint(f"hint_r{row}")])


def knob_hint(var):
    if WINDOWS or var not in HINTS:
        return ()
    return (image("hint", expr(f"$(custom:{var})"), "fill"),)


def emoji_strip(var, row):
    if WINDOWS:
        return ()
    on = expr("$(custom:emoji_on) == 1")
    return (box("emoji_bg", 0x000000, enabled=on),
            image("emoji", expr(f"$(custom:{var})"), "fill", enabled=on, y=v(-100 * row), height=v(300)))


def emoji_tile():
    return button([canvas(), box("box0", 0x000000),
                   image("emoji", expr("$(custom:emoji_tile)"), x=v(6), y=v(6), width=v(88), height=v(88))],
                  down=[post(EMOJI + "/emoji/tile")])


def switch_tile():
    return button([canvas(), box("box0", 0x000000), image("switch", expr("$(custom:switch_tile)"), "fill")],
                  down=[post(SWITCH + "/switch/tile/down")], up=[post(SWITCH + "/switch/tile/up")])


def agents_tile():
    return button([canvas(), box("box0", 0x000000),
                   image("dots", expr("$(custom:agents_svg)"), x=v(6), y=v(6), width=v(88), height=v(88))],
                  up=[post(AGENTS + "/agent/focus")],
                  released={HOLD_MS: [post(AGENTS + "/agent/read")], LONG_HOLD_MS: [post(AGENTS + "/agent/close")]})


def dictation_led():
    color = by_state("dictation", {"on": f"$(internal:time_unix) % 2 == 0 ? {0x00FF00} : 0", "off": 0xFFFFFF})
    return button([canvas(), box("box0", color)], down=ai("/dictation/down"), up=ai("/dictation/up"))


def awake_tile():
    return button([canvas(), box("box0", 0x000000),
                   image("sun", expr("$(custom:power_svg)"), x=v(6), y=v(6), width=v(88), height=v(88))],
                  down=[post(POWER + "/power/down")], up=[post(POWER + "/power/up")])


def headphones_tile():
    return button([canvas(), box("box0", 0x000000),
                   image("headphones", expr("$(custom:headphones_svg)"), x=v(6), y=v(6), width=v(88), height=v(88))],
                  down=[post(HEADPHONES + "/headphones/toggle")])


def input_tile():
    return button([canvas(), box("box0", 0x000000),
                   image("layout", expr("$(custom:input_svg)"), x=v(6), y=v(6), width=v(88), height=v(88))],
                  down=[post(INPUT + "/input/next")])


def wifi_tile():
    return button([canvas(), box("box0", 0x000000),
                   image("wifi", expr("$(custom:wifi_svg)"), x=v(6), y=v(6), width=v(88), height=v(88))],
                  up=[post(WIFI + "/wifi/touch")], held=[post(WIFI + "/wifi/power")])


def kvm_led():
    return button([canvas(), box("box0", expr("$(custom:kvm_led)"))], up=[post(KVM + "/kvm/windows")], held=[post(KVM + "/kvm/pip")])


def choice_gated(b, control):
    sets = control["steps"]["0"]["action_sets"]
    for key, edge in (("down", "down"), ("up", "up"), (str(HOLD_MS), "up")):
        if key not in sets:
            continue
        assert all(a["definitionId"] == "exec" for a in sets[key]), (b, key)
        fallback = " ; ".join(a["options"]["path"]["value"] for a in sets[key]) or "true"
        sets[key] = [sh(f"curl -fs -m 1 -X POST '{AGENTS}/choice/{edge}?b={b}' >/dev/null || {{ {fallback} ; }}")]
    background = next(layer for layer in control["style"]["layers"] if layer["id"] == "box0")
    color = background["color"]
    own = color["value"] if color["isExpression"] else str(color["value"])
    background["color"] = expr(f"$(custom:choice_on) == 1 ? $(custom:choice_{b}) : ({own})")
    return control


SCREEN_OFF = "$(custom:screen_off) == 1"


def dark_when_screen_off(control):
    layers = control["style"]["layers"]
    background = next((layer for layer in layers if layer["id"] == "box0"), None)
    if background:
        color = background["color"]
        own = color["value"] if color["isExpression"] else str(color["value"])
        background["color"] = expr(f"{SCREEN_OFF} ? 0 : ({own})")
    layers.append(box("dark", 0x000000, opacity=expr(f"{SCREEN_OFF} ? 100 : 0")))
    return control


def test_page():
    grid = {}
    for r in range(3):
        grid[(r, 0)] = logged(f"knob-L{r + 1}", f"KL{r + 1}", 0, rotary=True)
        grid[(r, 7)] = logged(f"knob-R{r + 1}", f"KR{r + 1}", 0, rotary=True)
        grid[(r, 1)] = logged(f"strip-L{r + 1}", f"SL{r + 1}", 0x303030)
        grid[(r, 6)] = logged(f"strip-R{r + 1}", f"SR{r + 1}", 0x303030)
        for c in range(2, 6):
            n = r * 4 + c - 1
            grid[(r, c)] = logged(f"tile-{n}", f"T{n}", 0x1F3A5F)
    for c in range(8):
        grid[(3, c)] = logged(f"button-{c + 1}", f"B{c + 1}", RAINBOW[c], 0x000000)
    return "TEST", grid


def media_page():
    grid = {
        (0, 0): button(glyph("volume-up-fill"), down=streamd("/volume/mute"), up=streamd("/volume/release"),
                       left=streamd("/volume/down"), right=streamd("/volume/up")),
        (1, 0): button(glyph("music-note-beamed"), down=[post(SEEK + "/track/down")], up=[post(SEEK + "/track/up")],
                       left=[post(SEEK + "/seek/back")], right=[post(SEEK + "/seek/forward")]),
        (2, 0): button(glyph("chat-dots"), down=[post(UNREAD + "/knob/down")], up=[post(UNREAD + "/knob/up")],
                       left=[post(UNREAD + "/knob/back")], right=[post(UNREAD + "/knob/forward")]),
        (0, 7): button(glyph("brightness-high"), down=brightness("/brightness/hold"), up=brightness("/brightness/release"),
                       left=brightness("/brightness/down"), right=brightness("/brightness/up")),
        **{(r, 1): volume_cell(r) for r in range(3)},
        (1, 2): play_pause(),
        (2, 2): mic_tile(),
        (2, 3): cam_tile(),
        (2, 4): day_tile(),
        (2, 5): clock(),
        **{(r, 6): ai_strip(r) for r in range(3)},
        (1, 7): ai_switch(),
        (2, 7): button(glyph("mouse"), down=[post(SCROLL + "/scroll/down")], up=[post(SCROLL + "/scroll/up")],
                       left=[post(SCROLL + "/scroll/back")], right=[post(SCROLL + "/scroll/forward")]),
        (1, 5): agents_tile(),
        (0, 2): headphones_tile(),
        (1, 3): emoji_tile(),
        (1, 4): switch_tile(),
        (0, 3): wifi_tile(),
        (0, 4): input_tile(),
        (0, 5): awake_tile(),
        (3, 6): dictation_led(),
        (3, 1): peek_led(),
        (3, 2): call_led("call_mic"),
        (3, 3): call_led("call_cam"),
        (3, 4): cal_led(),
        (3, 0): kvm_led(),
    }
    if WINDOWS:
        for cell in ((3, 0), (3, 1), (1, 3), (1, 4), (0, 2), (0, 3), (0, 4), (0, 5), (2, 3), (2, 4), (3, 3), (3, 4), (3, 6)):
            del grid[cell]
    else:
        for c in range(8):
            grid[(3, c)] = choice_gated(c + 1, grid.get((3, c)) or blank())
        for cell, control in grid.items():
            if cell != (0, 5):
                dark_when_screen_off(control)
    return "MEDIA", grid


def blank():
    return button([canvas(), box("box0", 0x000000)])


def add_windows_paging(page):
    for column, definition in (("5", "dec_page"), ("7", "inc_page")):
        control = page["controls"]["3"][column]
        control["steps"]["0"]["action_sets"]["up"].append(action(definition, {"surfaceId": "self"}))
        if page["name"] == "MEDIA":
            control["style"]["layers"][1]["color"] = v(0x202020)


def export(name, grid):
    controls = {}
    for r in range(4):
        for c in range(8):
            grid.setdefault((r, c), blank())
    for (r, c), control in sorted(grid.items()):
        controls.setdefault(str(r), {})[str(c)] = control
    return {
        "version": 12,
        "type": "page",
        "page": {
            "id": nid(),
            "name": name,
            "controls": controls,
            "gridSize": {"minColumn": 0, "maxColumn": 7, "minRow": 0, "maxRow": 3},
            "pageVariables": [],
        },
        "instances": {},
        "connectionCollections": [],
        "oldPageNumber": 1,
        "imageLibrary": [],
        "imageLibraryCollections": [],
    }


def control_id(r, c):
    if r == 3:
        return f"button-{c + 1}"
    return f"encoder-{r}-{c}" if c in (0, 7) else f"button-{r}-{c}"


def hold_controls(grid):
    return sorted(control_id(r, c) for (r, c), b in grid.items()
                  if str(HOLD_MS) in b["steps"]["0"]["action_sets"])


def hold_extra(grid):
    return sorted(f"{control_id(r, c)}:{k}" for (r, c), b in grid.items()
                  for k in b["steps"]["0"]["action_sets"] if k.isdigit() and int(k) > HOLD_MS)


def write(path, data):
    with open(path, "w") as f:
        json.dump(data, f, indent=1)


out = sys.argv[1]
for build in (test_page, media_page):
    rng.seed(build.__name__)
    name, grid = build()
    data = export(name, grid)
    if WINDOWS:
        add_windows_paging(data["page"])
    write(os.path.join(out, f"{name.lower()}-page.companionconfig"), data)
    if build is media_page:
        with open(os.path.join(out, "hold-controls.txt"), "w") as f:
            f.write(",".join(hold_controls(grid)) + "\n")
        with open(os.path.join(out, "hold-extra.txt"), "w") as f:
            f.write(",".join(hold_extra(grid)) + "\n")
write(os.path.join(out, "custom-variables.json"), CUSTOM_VARIABLES)
