-- ส่งทุกปุ่มที่กดในหน้าต่างวิดีโอไปให้โปรแกรมหลัก
local unpack = unpack or table.unpack
local function send(...) mp.commandv("script-message", "kmv", ...) end
local n = 0
local function bind(key, ...)
  local a = {...}
  n = n + 1
  mp.add_forced_key_binding(key, "kmv" .. n, function() send(unpack(a)) end, {repeatable = true})
end
mp.add_forced_key_binding("ANY_UNICODE", "kmv_text", function(e)
  if (e.event == "down" or e.event == "repeat" or e.event == "press") and e.key_text and e.key_text ~= "" then
    send("type", e.key_text)
  end
end, {repeatable = true, complex = true})
for i = 0, 9 do bind("KP" .. i, "type", tostring(i)) end
for k, v in pairs({
  SPACE = "space", BS = "bs", ESC = "esc", UP = "up", DOWN = "down", LEFT = "left", RIGHT = "right",
  ENTER = "enter", KP_ENTER = "enter", ["Shift+ENTER"] = "enter-first", ["Ctrl+ENTER"] = "enter-now",
  HOME = "restart", END = "next", INS = "key+", DEL = "key-", KP_INS = "key+", KP_DEL = "key-",
  PGUP = "tempo+", PGDWN = "tempo-", WHEEL_UP = "vol+", WHEEL_DOWN = "vol-",
  KP_MULTIPLY = "vocal", KP_ADD = "vol+", KP_SUBTRACT = "vol-", F3 = "vocal",
  F1 = "help", F2 = "menu", MBTN_RIGHT = "menu", F5 = "play", F6 = "pause", F9 = "update", F11 = "full",
}) do bind(k, v) end
local function mouse(what)
  local x, y = mp.get_mouse_pos()
  local _, h = mp.get_osd_size()
  if h and h > 0 then send(what, tostring(x * 1080 / h), tostring(y * 1080 / h)) end
end
mp.add_forced_key_binding("MBTN_LEFT", "kmv_click", function(e)
  if e.event == "down" or e.event == "press" then mouse("mdown") end
  if e.event == "up" or e.event == "press" then mouse("mup") end
end, {complex = true})
mp.add_forced_key_binding("MBTN_LEFT_DBL", "kmv_dbl", function() mouse("mdbl") end)
