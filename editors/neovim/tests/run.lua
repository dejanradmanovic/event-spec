-- The plugin's tests, in a headless Neovim:
--
--   nvim --headless --clean -l tests/run.lua
--
-- The integration tests run the plugin against the language server: EVENT_SPEC, the path of an
-- event-spec executable. Without it they're skipped.
local here = vim.fs.dirname(vim.fs.normalize(vim.fn.fnamemodify(debug.getinfo(1, 'S').source:sub(2), ':p')))
local plugin = vim.fs.dirname(here)
vim.opt.rtp:prepend(plugin)
vim.cmd('filetype on')

local server = os.getenv('EVENT_SPEC')
if server and server ~= '' then
  vim.g.event_spec_path = server
end
vim.cmd.runtime('plugin/event-spec.lua')

local tests, failures, skipped = {}, 0, 0
local function test(name, fn, opts)
  tests[#tests + 1] = { name = name, fn = fn, integration = opts and opts.integration }
end

local function eq(want, got, what)
  if not vim.deep_equal(want, got) then
    error(('%s\n  want: %s\n   got: %s'):format(what or 'not equal', vim.inspect(want), vim.inspect(got)), 2)
  end
end

local function ok(cond, what)
  if not cond then
    error(what or 'expected true', 2)
  end
end

local function wait(cond, what, ms)
  if not vim.wait(ms or 15000, cond, 20) then
    error('timed out: ' .. what, 2)
  end
end

local model = require('event-spec.model')

-- ── The catalog model ─────────────────────────────────────────────────────────────────────

local function version(v, status, published)
  return {
    version = v,
    status = status,
    uri = 'file:///w/specs/ns/ev/' .. v .. '.yaml',
    readOnly = false,
    published = published,
  }
end

local function event(versions, usage)
  return {
    namespace = 'checkout',
    name = 'order_placed',
    eventName = 'Order Placed',
    versions = versions,
    usage = usage or {},
  }
end

test('lists versions newest first', function()
  local vs = model.versions(event({ version('1-0-0', 'active'), version('1-1-0', 'draft') }), 'local')
  eq(
    { '1-1-0', '1-0-0' },
    vim.tbl_map(function(v)
      return v.version
    end, vs)
  )
end)

test("a local registry's latest draft can be deleted", function()
  local vs = model.versions(event({ version('1-0-0', 'active'), version('1-1-0', 'draft') }), 'local')
  eq(true, vs[1].discardable)
  eq(false, vs[2].discardable)
  -- In a git registry, a draft isn't enough: it may be in the tracking plan.
  eq(false, model.versions(event({ version('1-0-0', 'active'), version('1-1-0', 'draft') }), 'git')[1].discardable)
end)

test('an uncommitted latest version can be deleted, whatever its status', function()
  local ev = event({ version('1-0-0', 'active'), version('2-0-0', 'deleted') })
  local state = function(uri)
    return uri:match('2%-0%-0') and 'uncommitted' or nil
  end
  eq(true, model.versions(ev, 'git', state)[1].discardable)
  eq(false, model.versions(ev, 'git')[1].discardable)
end)

test('a version the server lacks is unpublished and can be deleted', function()
  local vs = model.versions(event({ version('1-0-0', 'active', true), version('1-1-0', 'active', false) }), 'server')
  eq('active · not published', vs[1].note)
  eq(true, vs[1].unpublished)
  eq(true, vs[1].discardable)
  eq(false, vs[2].unpublished)
end)

test('an event no source calls is unused', function()
  local ev = event({ version('1-0-0', 'active') }, { { source = 'web', used = false } })
  eq(true, model.unused(ev))
  eq('checkout/order_placed  Order Placed · 1-0-0 active · unused', model.event_label(ev))
  eq({ { label = 'web: not called' } }, model.calls(ev))
end)

test('lists each call', function()
  local ev = event({ version('1-0-0', 'active') }, {
    {
      source = 'web',
      used = true,
      locations = { { uri = 'file:///w/src/a.ts', line = 3 }, { uri = 'file:///w/src/b.ts', line = 9 } },
    },
  })
  eq(false, model.unused(ev))
  eq(
    { 'web: a.ts:3', 'web: b.ts:9' },
    vim.tbl_map(function(c)
      return c.label
    end, model.calls(ev))
  )
end)

test('filters by every word', function()
  local ev = event({ version('1-0-0', 'active') })
  ok(model.matches(ev, 'order checkout'))
  ok(model.matches(ev, 'PLACED'))
  ok(not model.matches(ev, 'order refund'))
end)

test('labels the registry', function()
  eq('local', model.registry_label({ mode = 'local' }))
  eq('git · main @ 3baa54e', model.registry_label({ mode = 'git', ref = 'main', commit = '3baa54e9f0' }))
  eq('server · registry.acme.dev', model.registry_label({ mode = 'server', url = 'https://registry.acme.dev/api' }))
end)

test('a registry-only event has nothing to make a version from', function()
  local ev = event({ { version = '1-0-0', status = 'active', uri = 'event-spec:/git/x.yaml', readOnly = true } })
  eq(false, model.is_local(ev))
  eq('active · read-only', model.versions(ev, 'git')[1].note)
  eq(false, model.versions(ev, 'git')[1].discardable)
end)

-- ── With the language server ──────────────────────────────────────────────────────────────

local commands = require('event-spec.commands')
local workspace = require('event-spec.workspace')

-- Prompts and pickers answer as a test says.
local picks = {}
local notes = {}
vim.ui.select = function(items, opts, on_choice)
  picks[#picks + 1] = { items = items, opts = opts, on_choice = on_choice }
end
vim.ui.input = function(opts, on_confirm)
  picks[#picks + 1] = { input = opts.prompt, on_confirm = on_confirm, default = opts.default }
end
vim.fn.confirm = function()
  return 1
end
vim.notify = function(msg, level)
  notes[#notes + 1] = { msg = msg, level = level }
end

local function labels(pick)
  local format = pick.opts.format_item or tostring
  return vim.tbl_map(format, pick.items)
end

--- Waits for the next picker or prompt, and answers it: an item by its label's start, or text.
local function answer(answer_with)
  wait(function()
    return #picks > 0
  end, 'a picker or a prompt for ' .. answer_with)
  local pick = table.remove(picks, 1)
  if pick.input then
    pick.on_confirm(answer_with)
    return pick
  end
  for i, label in ipairs(labels(pick)) do
    if vim.startswith(label, answer_with) then
      pick.on_choice(pick.items[i], i)
      return pick
    end
  end
  error('no item "' .. answer_with .. '" in ' .. vim.inspect(labels(pick)))
end

local function copy(from, to)
  vim.fn.mkdir(to, 'p')
  for name, kind in vim.fs.dir(from) do
    if kind == 'directory' then
      copy(vim.fs.joinpath(from, name), vim.fs.joinpath(to, name))
    else
      vim.uv.fs_copyfile(vim.fs.joinpath(from, name), vim.fs.joinpath(to, name))
    end
  end
end

local function stop_servers()
  for _, c in ipairs(vim.lsp.get_clients({ name = 'event_spec' })) do
    c:stop(true)
  end
  wait(function()
    return #vim.lsp.get_clients({ name = 'event_spec' }) == 0
  end, 'the servers to stop')
end

local function fresh_workspace()
  stop_servers()
  vim.cmd('silent! %bwipeout!')
  picks, notes = {}, {}
  local dir = vim.fs.normalize(vim.fn.tempname())
  copy(vim.fs.joinpath(here, 'workspace'), dir)
  vim.cmd.cd(vim.fn.fnameescape(dir))
  return dir
end

local function buffer_ends(suffix)
  return function()
    return vim.endswith(vim.fs.normalize(vim.api.nvim_buf_get_name(0)), suffix)
  end
end

local function read(path)
  return table.concat(vim.fn.readfile(path), '\n')
end

test('starts the server for a workspace file, and reports what validate does', function()
  local dir = fresh_workspace()
  vim.cmd.edit('sources/web.yaml')
  wait(function()
    return #vim.lsp.get_clients({ bufnr = 0, name = 'event_spec' }) > 0
  end, 'the server to attach')
  local client = vim.lsp.get_clients({ bufnr = 0, name = 'event_spec' })[1]
  eq(vim.fn.resolve(dir):lower():gsub('\\', '/'), vim.fn.resolve(client.root_dir):lower():gsub('\\', '/'), 'root')
  -- A destination the workspace doesn't have.
  vim.api.nvim_buf_set_lines(0, -1, -1, false, { 'destinations:', '  - nowhere' })
  wait(function()
    return #vim.diagnostic.get(0) > 0
  end, 'a diagnostic')
  ok(vim.diagnostic.get(0)[1].message:find('nowhere'), vim.diagnostic.get(0)[1].message)
end, { integration = true })

test('another YAML file gets no server', function()
  local dir = fresh_workspace()
  local other = vim.fs.normalize(vim.fn.tempname())
  vim.fn.mkdir(other, 'p')
  vim.fn.writefile({ 'on: push' }, vim.fs.joinpath(other, 'ci.yaml'))
  vim.cmd.edit(vim.fn.fnameescape(vim.fs.joinpath(other, 'ci.yaml')))
  vim.wait(500)
  eq(0, #vim.lsp.get_clients({ bufnr = 0, name = 'event_spec' }))
  ok(dir)
end, { integration = true })

test('lists the events, and opens a version', function()
  local dir = fresh_workspace()
  vim.cmd.enew()
  commands.events()
  local pick = answer('shop/order_placed')
  eq('Events (local)', pick.opts.prompt)
  eq({ 'shop/order_placed  Order Placed · 1-0-0 active · unused' }, labels(pick))
  pick = answer('Open 1-0-0')
  local actions = labels(pick)
  for _, want in ipairs({ 'Open 1-0-0 · active', 'web: not called', 'New version…', 'Deprecate…', 'Delete…' }) do
    ok(vim.tbl_contains(actions, want), want .. ' not in ' .. vim.inspect(actions))
  end
  wait(buffer_ends('specs/shop/order_placed/1-0-0.yaml'), 'the version to open')
  ok(dir)
end, { integration = true })

test('lists the sources and destinations', function()
  fresh_workspace()
  vim.cmd.enew()
  commands.sources()
  eq({ 'web  typescript' }, labels(answer('web')))
  wait(buffer_ends('sources/web.yaml'), 'the source to open')
  commands.destinations()
  eq({ 'amp  amplitude' }, labels(answer('amp')))
  wait(buffer_ends('destinations/amp.yaml'), 'the destination to open')
end, { integration = true })

test('makes a source, and completes its name', function()
  local dir = fresh_workspace()
  vim.cmd.enew()
  commands.new_source()
  answer('ios')
  answer('swift')
  wait(buffer_ends('sources/ios.yaml'), 'the new source to open')
  ok(read(vim.fs.joinpath(dir, 'sources/ios.yaml')):find('language: swift'))
  workspace.forget()
  local names = commands.complete('', 'EventSpec generate ')
  ok(vim.tbl_contains(names, 'ios') and vim.tbl_contains(names, 'web'), vim.inspect(names))
  eq({ 'new' }, commands.complete('ne', 'EventSpec ne'))
  eq({ 'destination' }, commands.complete('d', 'EventSpec new d'))
end, { integration = true })

test('makes a destination with its provider', function()
  local dir = fresh_workspace()
  vim.cmd.enew()
  commands.new_destination()
  answer('ph')
  answer('posthog')
  wait(buffer_ends('destinations/ph.yaml'), 'the new destination to open')
  ok(read(vim.fs.joinpath(dir, 'destinations/ph.yaml')):find('provider: posthog'))
end, { integration = true })

test('makes an event, its next version, and deletes that version', function()
  local dir = fresh_workspace()
  vim.cmd.enew()
  commands.new_event()
  answer('shop/cart_viewed')
  answer('track')
  wait(buffer_ends('specs/shop/cart_viewed/1-0-0.yaml'), 'the new event to open')

  commands.new_version()
  answer('minor')
  wait(buffer_ends('specs/shop/cart_viewed/1-1-0.yaml'), 'the new version to open')
  local path = vim.fs.joinpath(dir, 'specs/shop/cart_viewed/1-1-0.yaml')
  ok(vim.uv.fs_stat(path))

  -- A local registry's latest draft hasn't been released.
  commands.delete_version_command()
  wait(function()
    return not vim.uv.fs_stat(path)
  end, 'the version to be deleted')
  ok(vim.uv.fs_stat(vim.fs.joinpath(dir, 'specs/shop/cart_viewed/1-0-0.yaml')))
end, { integration = true })

test('deprecates and deletes an event as its next versions', function()
  local dir = fresh_workspace()
  vim.cmd.enew()
  commands.retire('shop/order_placed', 'deprecated')
  wait(buffer_ends('specs/shop/order_placed/1-1-0.yaml'), 'the deprecated version to open')
  ok(read(vim.fs.joinpath(dir, 'specs/shop/order_placed/1-1-0.yaml')):find('status: deprecated'))
  commands.retire('shop/order_placed', 'deleted')
  wait(buffer_ends('specs/shop/order_placed/2-0-0.yaml'), 'the deleted version to open')
  ok(read(vim.fs.joinpath(dir, 'specs/shop/order_placed/2-0-0.yaml')):find('status: deleted'))
end, { integration = true })

test('validates, showing the output', function()
  fresh_workspace()
  vim.cmd.enew()
  local shown = {}
  local show = vim.lsp.handlers['window/showMessage']
  vim.lsp.handlers['window/showMessage'] = function(_, result)
    shown[#shown + 1] = result.message
  end
  commands.validate()
  local passed = pcall(wait, function()
    return #shown > 0
  end, 'what validate reports')
  vim.lsp.handlers['window/showMessage'] = show
  ok(passed, 'validate showed nothing')
  ok(shown[1]:find('1 source'), shown[1])
end, { integration = true })

test("opens a registry item read-only, from the git registry's cache", function()
  local dir = fresh_workspace()
  local cache = vim.fs.joinpath(dir, '.cache')
  vim.fn.mkdir(vim.fs.joinpath(cache, 'specs/shop/cart_viewed'), 'p')
  vim.fn.writefile({
    '$schema: "https://event-spec.io/schemas/event/v1"',
    'namespace: shop',
    'name: cart_viewed',
    'event_name: Cart Viewed',
    'version: 1-0-0',
    'status: active',
    'type: track',
  }, vim.fs.joinpath(cache, 'specs/shop/cart_viewed/1-0-0.yaml'))
  vim.fn.writefile({
    'version: 1',
    'workspace: shop',
    'registry:',
    '  mode: git',
    '  remote: https://example.com/tracking-plan.git',
    '  cache_dir: ' .. cache,
    '  specs_dir: specs',
  }, vim.fs.joinpath(dir, 'event-spec.yaml'))
  vim.cmd.enew()
  commands.events('cart')
  local pick = answer('shop/cart_viewed')
  ok(vim.startswith(pick.opts.prompt, 'Events (git'), pick.opts.prompt)
  pick = answer('Open 1-0-0')
  -- Nothing to make a version from, delete or publish.
  eq({ 'Open 1-0-0 · active · read-only', 'web: not called' }, labels(pick))
  -- The name alone may give the buffer its filetype: wait for the text.
  wait(function()
    return vim.api.nvim_buf_get_name(0):match('^event%-spec:') and not vim.bo.modifiable
  end, 'the registry copy to open')
  eq('yaml', vim.bo.filetype)
  ok(
    vim.api.nvim_buf_get_lines(0, 0, -1, false)[3] == 'name: cart_viewed',
    vim.inspect(vim.api.nvim_buf_get_lines(0, 0, -1, false))
  )
  eq(false, vim.bo.modifiable)
  eq('nofile', vim.bo.buftype)
  -- It's not a workspace file, so no server attaches to it, and commands still find the workspace.
  eq(0, #vim.lsp.get_clients({ bufnr = 0, name = 'event_spec' }))
  ok(workspace.root(), 'no workspace from the registry copy')
end, { integration = true })

test('makes a workspace', function()
  stop_servers()
  vim.cmd('silent! %bwipeout!')
  picks = {}
  local dir = vim.fs.normalize(vim.fn.tempname())
  vim.fn.mkdir(dir, 'p')
  vim.cmd.cd(vim.fn.fnameescape(dir))
  commands.new_workspace()
  answer('shop')
  answer('local')
  wait(buffer_ends('event-spec.yaml'), 'event-spec.yaml to open')
  ok(read(vim.fs.joinpath(dir, 'event-spec.yaml')):find('shop'))
end, { integration = true })

-- ── Run ───────────────────────────────────────────────────────────────────────────────────

for _, t in ipairs(tests) do
  if t.integration and not vim.g.event_spec_path then
    skipped = skipped + 1
  else
    local passed, err = xpcall(t.fn, debug.traceback)
    if passed then
      io.stdout:write('ok   ' .. t.name .. '\n')
    else
      failures = failures + 1
      io.stdout:write('FAIL ' .. t.name .. '\n  ' .. tostring(err):gsub('\n', '\n  ') .. '\n')
    end
  end
end
stop_servers()
io.stdout:write(
  ('\n%d tests, %d failed, %d skipped%s\n'):format(
    #tests,
    failures,
    skipped,
    skipped > 0 and ' (set EVENT_SPEC to run the integration tests)' or ''
  )
)
os.exit(failures > 0 and 1 or 0)
