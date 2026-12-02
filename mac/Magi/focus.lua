local a = rex.args
local function must(v, err)
  if v ~= nil then
    return v
  end
  error(err, 0)
end
local found = must(rex.call("target.resolve", { kinds = { "session" }, queries = { a.block } })).results[1]
if found.status ~= "resolved" then
  io.stderr:write(found.reason, "\n")
  rex.stop(3)
end
local session = found.target.session_id
must(rex.call("session.attach", { session_id = session }))
must(rex.call("session.focus_block", { session_id = session, block_id = a.block }))
return session
