local a = rex.args
local function must(v, err)
  if v ~= nil then
    return v
  end
  if err:find("code=session_not_found", 1, true) or err:find("code=not_found", 1, true) then
    io.stderr:write(err, "\n")
    rex.stop(3)
  end
  error(err, 0)
end
local function shell(command)
  return { block = { flavor = "com.superlogical.terminal.shell", options = { cwd = a.cwd, command = command } } }
end
