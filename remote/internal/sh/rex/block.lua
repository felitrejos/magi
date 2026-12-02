local found = must(rex.call("target.resolve", { kinds = { "session" }, queries = { a.block } })).results[1]
if found.status ~= "resolved" then
  io.stderr:write(found.reason, "\n")
  rex.stop(3)
end
return found.target.session_id
