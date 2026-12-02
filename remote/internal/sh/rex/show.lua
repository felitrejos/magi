local shown, errors = 0, {}
for _, c in ipairs(must(rex.call("client.list", { kinds = { "app" } })).clients or {}) do
  if c.connection_state ~= "lost" then
    local _, err = rex.call("client.perform", { client_id = c.client_id, action = "session.select", timeout_ms = 5000, args = { session_id = a.session, window_id = a.window } })
    if err == nil then
      shown = shown + 1
    else
      errors[#errors + 1] = err
    end
  end
end
return { shown = shown, errors = #errors > 0 and errors or nil }
