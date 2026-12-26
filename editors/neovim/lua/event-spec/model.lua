-- What the pickers show of the catalog, with the same rules as the other editors: which version
-- can be deleted, which is not published, which event no source calls.
local M = {}

---@param s any
local function str(s)
  return type(s) == 'string' and s or ''
end

---@param t any
local function list(t)
  return type(t) == 'table' and t or {}
end

--- The registry, as the pickers' prompt shows it: local, the git ref and commit, or the server's host.
---@param r table?
function M.registry_label(r)
  if type(r) ~= 'table' then
    return ''
  end
  local mode = str(r.mode)
  if mode == 'git' then
    local s = 'git'
    if str(r.ref) ~= '' then
      s = s .. ' · ' .. r.ref
    end
    if str(r.commit) ~= '' then
      s = s .. ' @ ' .. r.commit:sub(1, 7)
    end
    return s
  elseif mode == 'server' then
    local host = str(r.url):match('^%a[%w+.-]*://([^/:]+)') or str(r.url)
    return host == '' and 'server' or 'server · ' .. host
  end
  return mode
end

---@param ev table
function M.event_id(ev)
  return str(ev.namespace) .. '/' .. str(ev.name)
end

--- Whether no source that includes the event calls it.
---@param ev table
function M.unused(ev)
  local usage = list(ev.usage)
  if #usage == 0 then
    return false
  end
  for _, u in ipairs(usage) do
    if u.used then
      return false
    end
  end
  return true
end

--- Whether the event has a version file in the workspace, to make the next version from.
---@param ev table
function M.is_local(ev)
  for _, v in ipairs(list(ev.versions)) do
    if not v.readOnly then
      return true
    end
  end
  return false
end

---@param ev table
function M.latest(ev)
  local versions = list(ev.versions)
  return versions[#versions]
end

--- The event's versions, newest first, with what can be done with each. A version not released
--- yet can be deleted: one a server registry doesn't have, else the latest while it's a local
--- registry's draft or its file has never been committed.
---@param ev table
---@param mode string? The registry mode.
---@param state? fun(uri: string): string? A file's state: "uncommitted", "changed" or nil.
---@return table[]
function M.versions(ev, mode, state)
  local versions = list(ev.versions)
  local out = {}
  for i, v in ipairs(versions) do
    local latest = i == #versions
    local unpublished = v.published == false and not v.readOnly
    local unreleased = v.published == false
      or (
        latest
        and not v.readOnly
        and ((mode == 'local' and v.status == 'draft') or (state ~= nil and state(v.uri) == 'uncommitted'))
      )
    local notes = { str(v.status) }
    if v.published == false then
      notes[#notes + 1] = 'not published'
    end
    if v.readOnly then
      notes[#notes + 1] = 'read-only'
    end
    table.insert(out, 1, {
      version = str(v.version),
      status = str(v.status),
      uri = v.uri,
      read_only = v.readOnly and true or false,
      unpublished = unpublished,
      discardable = unreleased and not v.readOnly or false,
      note = table.concat(notes, ' · '),
    })
  end
  return out
end

--- An event as a picker shows it: its id, then its event name and whether it's unused.
---@param ev table
function M.event_label(ev)
  local notes = {}
  if str(ev.eventName) ~= '' then
    notes[#notes + 1] = ev.eventName
  end
  local latest = M.latest(ev)
  if latest then
    notes[#notes + 1] = str(latest.version) .. ' ' .. str(latest.status)
  end
  if M.unused(ev) then
    notes[#notes + 1] = 'unused'
  end
  local label = M.event_id(ev)
  if #notes > 0 then
    label = label .. '  ' .. table.concat(notes, ' · ')
  end
  return label
end

--- Each source that includes the event, and where its code calls it.
---@param ev table
---@return { label: string, uri: string?, line: integer? }[]
function M.calls(ev)
  local out = {}
  for _, u in ipairs(list(ev.usage)) do
    local locations = list(u.locations)
    if not u.used then
      out[#out + 1] = { label = str(u.source) .. ': not called' }
    else
      for _, l in ipairs(locations) do
        local uri = str(l.uri)
        out[#out + 1] = {
          label = str(u.source) .. ': ' .. (uri:match('[^/]+$') or uri) .. ':' .. tostring(l.line),
          uri = l.uri,
          line = l.line,
        }
      end
    end
  end
  return out
end

--- Whether every word of filter is in the event's id or event name, case ignored.
---@param ev table
---@param filter string
function M.matches(ev, filter)
  local text = (M.event_id(ev) .. ' ' .. str(ev.eventName)):lower()
  for word in filter:lower():gmatch('%S+') do
    if not text:find(word, 1, true) then
      return false
    end
  end
  return true
end

---@param item table A source or destination.
---@param detail string?
function M.file_label(item, detail)
  local label = str(item.name)
  local notes = {}
  if str(detail) ~= '' then
    notes[#notes + 1] = detail
  end
  if item.readOnly then
    notes[#notes + 1] = 'read-only'
  end
  if #notes > 0 then
    label = label .. '  ' .. table.concat(notes, ' · ')
  end
  return label
end

--- The version a URI is, with its event, if the catalog has it.
---@param catalog table
---@param uri string
---@return table? event, table? version
function M.find_version(catalog, uri)
  local want = M.uri_key(uri)
  for _, ev in ipairs(list(catalog.events)) do
    for _, v in ipairs(list(ev.versions)) do
      if v.uri and M.uri_key(v.uri) == want then
        return ev, v
      end
    end
  end
end

--- A URI to compare: a file's path is case-insensitive on Windows, and its drive letter may be
--- encoded or not.
---@param uri string
function M.uri_key(uri)
  if uri:match('^file:') then
    local path = vim.fs.normalize(vim.uri_to_fname(uri))
    if vim.fn.has('win32') == 1 then
      path = path:lower()
    end
    return 'file:' .. path
  end
  return uri
end

return M
