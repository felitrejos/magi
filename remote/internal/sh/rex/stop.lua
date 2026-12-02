must(rex.call("session.attach", { session_id = a.session }))
if rex.call("block.method", { session_id = a.session, block_id = a.block, method = "write", args = { data = "\3" } }) then
  rex.wait("block_closed", { block_id = a.block }, 3)
end
