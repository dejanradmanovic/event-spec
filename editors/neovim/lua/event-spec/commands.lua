-- :EventSpec and its subcommands. Pickers use vim.ui.select and prompts vim.ui.input, which
-- Telescope, fzf-lua, snacks or dressing take over when they're installed.
local workspace = require('event-spec.workspace')
local model = require('event-spec.model')

local M = {}

local function notify(msg, level)
  vim.notify('Event Spec: ' .. msg, level or vim.log.levels.INFO)
end

local function list(t)
  return type(t) == 'table' and t or {}
end

--- Opens a catalog item: its file, or a registry item's read-only copy.
---@param uri string
---@param line integer? 1-based.
---@param root string? The workspace it's from, for a registry item.
function M.open(uri, line, root)
  if type(uri) ~= 'string' or uri == '' then
    return
  end
  if uri:match('^file:') then
    vim.cmd.edit(vim.fn.fnameescape(vim.uri_to_fname(uri)))
  else
    local document = require('event-spec.document')
    document.remember(uri, root)
    vim.cmd.edit(vim.fn.fnameescape(document.buffer_name(uri)))
  end
  if line and line > 0 then
    pcall(vim.api.nvim_win_set_cursor, 0, { line, 0 })
  end
end

--- A scaffolding command's file, opened.
local function open_result(result, root)
  if type(result) == 'table' and result.uri then
    M.open(result.uri, nil, root)
  end
end

---@param prompt string
---@param callback fun(value: string)
---@param default? string
local function input(prompt, callback, default)
  vim.ui.input({ prompt = prompt .. ': ', default = default }, function(value)
    value = value and vim.trim(value) or ''
    if value ~= '' then
      callback(value)
    end
  end)
end

---@param items any[]
---@param prompt string
---@param callback fun(item: any)
---@param format? fun(item: any): string
local function select(items, prompt, callback, format)
  if #items == 0 then
    return
  end
  vim.ui.select(items, { prompt = prompt, format_item = format }, function(item)
    if item ~= nil then
      callback(item)
    end
  end)
end

---@param message string
---@param action string
local function confirm(message, action)
  return vim.fn.confirm(message, '&' .. action .. '\n&Cancel', 2, 'Question') == 1
end

-- ── Pickers ───────────────────────────────────────────────────────────────────────────────

--- The workspace's events. Choosing one offers its versions, where it's called, and what can be
--- done with it.
---@param filter? string Words the events' id or event name must have.
function M.events(filter)
  workspace.catalog(function(catalog, client, root)
    local events = {}
    for _, ev in ipairs(list(catalog.events)) do
      if not filter or model.matches(ev, filter) then
        events[#events + 1] = ev
      end
    end
    if #events == 0 then
      return notify(
        filter and 'no event matches "' .. filter .. '"' or 'the workspace has no events yet: :EventSpec new event'
      )
    end
    local prompt = 'Events (' .. model.registry_label(catalog.registry) .. ')'
    select(events, prompt, function(ev)
      M.event_actions(ev, catalog, client, root)
    end, model.event_label)
  end)
end

--- What can be done with an event: open a version, go to a call, and the next version,
--- deprecate, delete, delete a version or publish it where that applies.
function M.event_actions(ev, catalog, client, root)
  local mode = catalog.registry and catalog.registry.mode
  local versions = model.versions(ev, mode, require('event-spec.git').uri_state)
  local id = model.event_id(ev)
  local actions = {}
  local function add(label, run)
    actions[#actions + 1] = { label = label, run = run }
  end
  for _, v in ipairs(versions) do
    add('Open ' .. v.version .. ' · ' .. v.note, function()
      M.open(v.uri, nil, root)
    end)
  end
  for _, call in ipairs(model.calls(ev)) do
    add(call.label, call.uri and function()
      M.open(call.uri, call.line)
    end or function() end)
  end
  local latest = versions[1]
  if model.is_local(ev) then
    add('New version…', function()
      M.new_version({ event = id })
    end)
    if latest and latest.status ~= 'deprecated' then
      add('Deprecate…', function()
        M.retire(id, 'deprecated')
      end)
    end
    if latest and latest.status ~= 'deleted' then
      add('Delete…', function()
        M.retire(id, 'deleted')
      end)
    end
  end
  for _, v in ipairs(versions) do
    if v.unpublished then
      add('Publish ' .. v.version, function()
        M.publish({ v.uri })
      end)
    end
  end
  for _, v in ipairs(versions) do
    if v.discardable then
      add('Delete version ' .. v.version .. '…', function()
        M.delete_version(v.uri, id .. '@' .. v.version)
      end)
    end
  end
  select(actions, id, function(a)
    a.run()
  end, function(a)
    return a.label
  end)
end

local function files_picker(kind, title, detail)
  workspace.catalog(function(catalog, _, root)
    local items = list(catalog[kind])
    if #items == 0 then
      return notify('the workspace has no ' .. kind .. ' yet: :EventSpec new ' .. kind:gsub('s$', ''))
    end
    select(items, title, function(item)
      M.open(item.uri, nil, root)
    end, function(item)
      return model.file_label(item, item[detail])
    end)
  end)
end

function M.sources()
  files_picker('sources', 'Sources', 'language')
end

function M.destinations()
  files_picker('destinations', 'Destinations', 'provider')
end

-- ── New ───────────────────────────────────────────────────────────────────────────────────

local function with_choices(callback)
  workspace.request('event-spec/choices', nil, function(choices, client, root)
    callback(choices or {}, client, root)
  end)
end

--- Makes event-spec.yaml in the working directory, with event-spec init, and opens it.
function M.new_workspace()
  local cwd = vim.fn.getcwd()
  local existing = vim.fs.root(cwd, 'event-spec.yaml')
  if existing then
    return notify('already in a workspace: ' .. vim.fs.joinpath(existing, 'event-spec.yaml'), vim.log.levels.WARN)
  end
  input('Workspace name', function(name)
    select({ 'local', 'git', 'server' }, 'Where the specs are kept', function(registry)
      local function run(extra)
        local cmd = { require('event-spec').executable(), 'init', name, '--registry', registry }
        vim.list_extend(cmd, extra)
        vim.system(cmd, { cwd = cwd, text = true }, function(result)
          vim.schedule(function()
            if result.code ~= 0 then
              return notify(vim.trim(result.stderr ~= '' and result.stderr or result.stdout), vim.log.levels.ERROR)
            end
            vim.cmd.edit(vim.fn.fnameescape(vim.fs.joinpath(cwd, 'event-spec.yaml')))
          end)
        end)
      end
      if registry == 'git' then
        input('Tracking plan repository (clone URL)', function(remote)
          run({ '--remote', remote })
        end)
      elseif registry == 'server' then
        input('Registry server URL', function(url)
          run({ '--url', url })
        end)
      else
        run({})
      end
    end, function(r)
      return ({
        ['local'] = 'local: in this repository',
        git = 'git: a tracking plan repository',
        server = 'server: a registry server',
      })[r]
    end)
  end, vim.fs.basename(cwd))
end

function M.new_event()
  with_choices(function(choices)
    input('Event (namespace/name)', function(event)
      select(list(choices.eventTypes), 'Type', function(type)
        workspace.execute('event-spec.new.event', { { event = event, type = type } }, open_result)
      end)
    end)
  end)
end

function M.new_source()
  with_choices(function(choices)
    input('Source name', function(name)
      select(list(choices.languages), 'Language', function(language)
        workspace.execute('event-spec.new.source', { { name = name, language = language } }, open_result)
      end)
    end)
  end)
end

function M.new_destination()
  with_choices(function(choices)
    input('Destination name', function(name)
      select(list(choices.providers), 'Provider', function(provider)
        workspace.execute('event-spec.new.destination', { { name = name, provider = provider } }, open_result)
      end)
    end)
  end)
end

--- The event a command is about: its argument, else the current buffer's spec, else one picked
--- from the workspace's events that have a version file here.
---@param arg string?
---@param prompt string
---@param callback fun(target: { event?: string, file?: string })
local function target_event(arg, prompt, callback)
  if arg and arg ~= '' then
    return callback({ event = arg })
  end
  workspace.catalog(function(catalog)
    local name = vim.api.nvim_buf_get_name(0)
    if name ~= '' and vim.bo.buftype == '' then
      local ev = model.find_version(catalog, vim.uri_from_fname(name))
      if ev then
        return callback({ event = model.event_id(ev) })
      end
    end
    local events = vim.tbl_filter(model.is_local, list(catalog.events))
    if #events == 0 then
      return notify('the workspace has no event specs to make a version of', vim.log.levels.WARN)
    end
    select(events, prompt, function(ev)
      callback({ event = model.event_id(ev) })
    end, model.event_label)
  end)
end

--- Makes an event's next version, a draft, and opens it.
---@param target { event?: string }?
function M.new_version(target)
  local function make(t)
    with_choices(function(choices)
      local bumps = list(choices.bumps)
      -- minor first: the usual bump.
      table.sort(bumps, function(a, b)
        local order = { minor = 1, patch = 2, major = 3 }
        return (order[a] or 9) < (order[b] or 9)
      end)
      select(bumps, 'New version of ' .. t.event .. ': bump', function(bump)
        local args = { event = t.event, bump = bump }
        workspace.execute('event-spec.new.version', { args }, open_result)
      end, function(b)
        return ({
          major = 'major: a breaking change, such as a property removed or renamed',
          minor = 'minor: a compatible change, such as a property added',
          patch = 'patch: a fix that changes no property, such as a description',
        })[b] or b
      end)
    end)
  end
  if target and target.event then
    return make(target)
  end
  target_event(nil, 'New version of', make)
end

--- Deprecates or deletes an event: every change to an event is a new version, so this makes its
--- next one with that status, minor for deprecated and major for deleted, and opens it.
---@param event string?
---@param status "deprecated"|"deleted"
function M.retire(event, status)
  local deleted = status == 'deleted'
  target_event(event, deleted and 'Delete event' or 'Deprecate event', function(t)
    workspace.request('event-spec/choices', nil, function(_, client)
      -- An older event-spec ignores the status, and would make a draft.
      if not workspace.has(client, 'versionStatus') then
        return notify(
          'deprecating and deleting an event need a newer event-spec than the one running',
          vim.log.levels.ERROR
        )
      end
      local message = deleted
          and ('Delete ' .. t.event .. '?\n\nThis makes its next major version, with status deleted: the versions before it stay, so sources that pin one keep working. Generated code leaves a deleted event out.')
        or (
          'Deprecate '
          .. t.event
          .. '?\n\nThis makes its next minor version, with status deprecated. Tracking it still works, with a warning.'
        )
      if not confirm(message, deleted and 'Delete' or 'Deprecate') then
        return
      end
      local args = { event = t.event, bump = deleted and 'major' or 'minor', status = status }
      workspace.execute('event-spec.new.version', { args }, open_result)
    end)
  end)
end

--- Deletes a version that hasn't been released: its file, and any buffer of it.
---@param uri string
---@param label string
function M.delete_version(uri, label)
  local path = vim.uri_to_fname(uri)
  local message = 'Delete '
    .. label
    .. '?\n\nIt has not been released, so its file is deleted, and the versions before it stay as they are:\n'
    .. vim.fn.fnamemodify(path, ':~:.')
  if not confirm(message, 'Delete') then
    return
  end
  local buf = vim.fn.bufnr(path)
  if buf > 0 then
    vim.api.nvim_buf_delete(buf, { force = true })
  end
  local ok, err = os.remove(path)
  if not ok then
    return notify("couldn't delete " .. path .. ': ' .. tostring(err), vim.log.levels.ERROR)
  end
  workspace.files_changed({ { uri = uri, type = 3 } })
end

--- :EventSpec delete-version: the current buffer's version, else one picked from those that can
--- be deleted.
function M.delete_version_command()
  workspace.catalog(function(catalog)
    local mode = catalog.registry and catalog.registry.mode
    local candidates = {}
    for _, ev in ipairs(list(catalog.events)) do
      for _, v in ipairs(model.versions(ev, mode, require('event-spec.git').uri_state)) do
        if v.discardable then
          candidates[#candidates + 1] = { uri = v.uri, label = model.event_id(ev) .. '@' .. v.version }
        end
      end
    end
    local name = vim.api.nvim_buf_get_name(0)
    if name ~= '' and vim.bo.buftype == '' then
      local here = model.uri_key(vim.uri_from_fname(name))
      for _, c in ipairs(candidates) do
        if model.uri_key(c.uri) == here then
          return M.delete_version(c.uri, c.label)
        end
      end
    end
    if #candidates == 0 then
      return notify('no version can be deleted: only one not released yet can', vim.log.levels.WARN)
    end
    select(candidates, 'Delete version', function(c)
      M.delete_version(c.uri, c.label)
    end, function(c)
      return c.label
    end)
  end)
end

-- ── Registry and code ─────────────────────────────────────────────────────────────────────

--- Checks the workspace, or only what concerns one source.
---@param source string?
function M.validate(source)
  vim.cmd('silent! wall')
  workspace.execute('event-spec.validate', source and { source } or {})
end

--- Generates the tracking code of the given sources, or of all of them.
---@param sources string[]
function M.generate(sources)
  vim.cmd('silent! wall')
  workspace.execute('event-spec.generate', sources)
end

function M.pull()
  workspace.execute('event-spec.pull', {})
end

--- Publishes event spec versions to a server registry: the files given, else the current
--- buffer's, else picked from those the server doesn't have yet.
---@param files string[]?
function M.publish(files)
  vim.cmd('silent! wall')
  if files and #files > 0 then
    local uris = vim.tbl_map(function(f)
      -- A URI's scheme has two letters or more; C: is a drive.
      return f:match('^%a[%w+.-]+:') and f or vim.uri_from_fname(vim.fn.fnamemodify(f, ':p'))
    end, files)
    return workspace.execute('event-spec.publish', uris)
  end
  workspace.catalog(function(catalog)
    local name = vim.api.nvim_buf_get_name(0)
    if name ~= '' and vim.bo.buftype == '' then
      local uri = vim.uri_from_fname(name)
      if model.find_version(catalog, uri) then
        return workspace.execute('event-spec.publish', { uri })
      end
    end
    local pending = {}
    for _, ev in ipairs(list(catalog.events)) do
      for _, v in ipairs(list(ev.versions)) do
        if v.published == false and not v.readOnly then
          pending[#pending + 1] = { uri = v.uri, label = model.event_id(ev) .. '@' .. v.version }
        end
      end
    end
    if #pending == 0 then
      return notify('every version is published')
    end
    local choices = vim.list_extend({ { label = 'All ' .. #pending .. ' not published' } }, pending)
    select(choices, 'Publish', function(c)
      local uris = c.uri and { c.uri } or vim.tbl_map(function(p)
        return p.uri
      end, pending)
      workspace.execute('event-spec.publish', uris)
    end, function(c)
      return c.label
    end)
  end)
end

-- ── :EventSpec ────────────────────────────────────────────────────────────────────────────

local new = {
  workspace = M.new_workspace,
  event = M.new_event,
  source = M.new_source,
  destination = M.new_destination,
  version = function(args)
    if args[1] then
      M.new_version({ event = args[1] })
    else
      M.new_version()
    end
  end,
}

---@type table<string, fun(args: string[])>
M.subcommands = {
  events = function(args)
    M.events(#args > 0 and table.concat(args, ' ') or nil)
  end,
  sources = M.sources,
  destinations = M.destinations,
  new = function(args)
    local kind = table.remove(args, 1)
    if not new[kind] then
      return notify('new what? workspace, event, source, destination or version', vim.log.levels.ERROR)
    end
    new[kind](args)
  end,
  validate = function(args)
    M.validate(args[1])
  end,
  generate = M.generate,
  pull = M.pull,
  publish = M.publish,
  deprecate = function(args)
    M.retire(args[1], 'deprecated')
  end,
  delete = function(args)
    M.retire(args[1], 'deleted')
  end,
  ['delete-version'] = M.delete_version_command,
  refresh = function()
    workspace.files_changed()
  end,
}

---@param opts { fargs: string[] }
function M.run(opts)
  local args = vim.deepcopy(opts.fargs)
  local name = table.remove(args, 1) or 'events'
  local sub = M.subcommands[name]
  if not sub then
    return notify('no such command: ' .. name .. '. See :help event-spec-commands', vim.log.levels.ERROR)
  end
  sub(args)
end

local function names(items, field)
  local out = {}
  for _, item in ipairs(list(items)) do
    out[#out + 1] = field and item[field] or model.event_id(item)
  end
  return out
end

--- Completes :EventSpec's subcommands and their arguments.
---@param lead string
---@param line string
function M.complete(lead, line)
  local words = vim.split(line, '%s+', { trimempty = true })
  local n = #words - (lead == '' and 0 or 1) -- words before the one being completed
  local candidates
  if n <= 1 then
    candidates = vim.tbl_keys(M.subcommands)
  elseif words[2] == 'new' and n == 2 then
    candidates = vim.tbl_keys(new)
  else
    local sub = words[2]
    local catalog
    local function cat()
      catalog = catalog or workspace.cached() or {}
      return catalog
    end
    if sub == 'validate' and n == 2 or sub == 'generate' then
      candidates = names(cat().sources, 'name')
    elseif
      (sub == 'deprecate' or sub == 'delete') and n == 2 or (sub == 'new' and words[3] == 'version' and n == 3)
    then
      candidates = names(vim.tbl_filter(model.is_local, list(cat().events)))
    elseif sub == 'publish' then
      return vim.fn.getcompletion(lead, 'file')
    else
      candidates = {}
    end
  end
  table.sort(candidates)
  return vim.tbl_filter(function(c)
    return vim.startswith(c, lead)
  end, candidates)
end

return M
