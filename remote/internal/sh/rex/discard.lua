local view = must(rex.call("session.attach", { session_id = a.session })).view
if a.created then
  local others = false
  for _, w in ipairs(view.windows or {}) do
    others = others or w.window_id ~= a.window
  end
  if not others then
    must(rex.call("session.destroy", { session_id = a.session }))
    return
  end
end
must(rex.call("session.close_window", { session_id = a.session, window_id = a.window }))
