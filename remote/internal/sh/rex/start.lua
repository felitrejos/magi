for _, s in ipairs(must(rex.call("session.attach_all", { event_scope = "session" })).sessions or {}) do
  if s.label:lower() == a.group:lower() then
    local w = must(rex.call("session.new_window", { session_id = s.session_id, window_label = a.label, focus = a.focus, layout = shell(a.command) }))
    return { session = s.session_id, window = w.window_id, block = w.block_ids[1] }
  end
end
local s = must(rex.call("session.create", { label = a.group, initial_windows = { { window_label = a.label, layout = shell(a.command) } } }))
return { session = s.session_id, window = s.initial_windows[1].window_id, block = s.initial_windows[1].block_ids[1], created = true }
