must(rex.call("session.attach", { session_id = a.session }))
local anchor, direction, ratio = a.anchor, "vertical", 0.65
for _, command in ipairs(a.commands) do
  local s = must(rex.call("session.new_split", { session_id = a.session, anchor_id = anchor, direction = direction, side = "after", ratio = ratio, focus = false, layout = shell(command) }))
  anchor, direction, ratio = s.block_ids[1], "horizontal", 0.5
end
