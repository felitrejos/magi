local versions = {}
for _, label in ipairs(a.hosts) do
  local version = rex.server(label).call("server.version")
  if version ~= nil then
    versions[label] = version.rex_version
  end
end
return next(versions) and versions or nil
