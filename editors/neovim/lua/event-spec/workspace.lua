-- The workspace a command works on, and its language server: the one Neovim started for the
-- workspace's YAML files, or one this starts, so commands work from any buffer in it.
local M = {}

local MARKER = 'event-spec.yaml'

--- The workspace folder for the current buffer's file, else for the working directory.
---@return string?
function M.root()
  local name = vim.api.nvim_buf_get_name(0)
  if name ~= '' and vim.bo.buftype == '' then
    local root = vim.fs.root(name, MARKER)
    if root then
      return root
    end
  end
  local uri_root = vim.b.event_spec_root
  if uri_root then
    return uri_root
  end
  return vim.fs.root(vim.fn.getcwd(), MARKER)
end

---@param path string
local function key(path)
  local p = vim.fs.normalize(path)
  if vim.fn.has('win32') == 1 then
    p = p:lower()
  end
  return p
end

--- The running language server for root, if any.
---@param root string
---@return vim.lsp.Client?
function M.running(root)
  for _, c in ipairs(vim.lsp.get_clients({ name = 'event_spec' })) do
    if c.root_dir and key(c.root_dir) == key(root) and not c:is_stopped() then
      return c
    end
  end
end

--- Calls back with the language server for root once it's initialized, starting it if needed.
---@param root string
---@param callback fun(client: vim.lsp.Client)
function M.client(root, callback)
  local client = M.running(root)
  if not client then
    local config = vim.deepcopy(vim.lsp.config.event_spec or {})
    config.name = 'event_spec'
    config.root_dir = root
    config.workspace_folders = nil
    local id = vim.lsp.start(config, { attach = false })
    client = id and vim.lsp.get_client_by_id(id)
    if not client then
      vim.notify(
        'Event Spec: the language server did not start. Check that event-spec is installed, or set its path: :help event-spec-setup',
        vim.log.levels.ERROR
      )
      return
    end
  end
  -- Requests must wait for the server's answer to initialize.
  local deadline = vim.uv.now() + 30000
  local function wait()
    if client:is_stopped() then
      vim.notify('Event Spec: the language server stopped. See :checkhealth event-spec', vim.log.levels.ERROR)
    elseif client.initialized then
      callback(client)
    elseif vim.uv.now() > deadline then
      vim.notify('Event Spec: the language server did not answer', vim.log.levels.ERROR)
    else
      vim.defer_fn(wait, 20)
    end
  end
  wait()
end

local function missing()
  vim.notify(
    'Event Spec: not in a workspace, no event-spec.yaml here or above. :EventSpec new workspace makes one.',
    vim.log.levels.WARN
  )
end

--- Sends a request to the current workspace's server, and calls back with its result.
---@param method string
---@param params table?
---@param callback fun(result: any, client: vim.lsp.Client, root: string)
function M.request(method, params, callback)
  local root = M.root()
  if not root then
    return missing()
  end
  M.client(root, function(client)
    client:request(method, params or vim.empty_dict(), function(err, result)
      if err then
        vim.notify('Event Spec: ' .. (err.message or tostring(err)), vim.log.levels.ERROR)
        return
      end
      callback(result, client, root)
    end)
  end)
end

--- Runs one of the server's commands. It shows what the command printed.
---@param command string
---@param arguments any[]?
---@param callback? fun(result: any, client: vim.lsp.Client, root: string)
function M.execute(command, arguments, callback)
  M.request('workspace/executeCommand', { command = command, arguments = arguments }, function(result, client, root)
    if callback then
      callback(result, client, root)
    end
  end)
end

local cached

--- The workspace's catalog: events, sources and destinations, from any registry mode.
---@param callback fun(catalog: table, client: vim.lsp.Client, root: string)
function M.catalog(callback)
  M.request('event-spec/catalog', nil, function(catalog, client, root)
    cached = { root = key(root), catalog = catalog }
    callback(catalog, client, root)
  end)
end

--- The catalog last read for the current workspace, for completing a command's arguments.
---@return table?
function M.cached()
  local root = M.root()
  if cached and root and cached.root == key(root) then
    return cached.catalog
  end
  -- A server that's running answers at once.
  local client = root and M.running(root)
  if client and client.initialized then
    local response = client:request_sync('event-spec/catalog', vim.empty_dict(), 1000)
    if response and response.result then
      cached = { root = key(root), catalog = response.result }
      return response.result
    end
  end
end

function M.forget()
  cached = nil
end

--- Tells the workspaces' servers that files may have changed outside Neovim, such as after a git
--- checkout: they check the workspace again, and the catalog may have changed.
---@param changes? lsp.FileEvent[]
function M.files_changed(changes)
  for _, c in ipairs(vim.lsp.get_clients({ name = 'event_spec' })) do
    if c.initialized and not c:is_stopped() then
      c:notify('workspace/didChangeWatchedFiles', { changes = changes or {} })
    end
  end
  M.forget()
end

--- Whether the server says it offers a feature, under experimental.eventSpec.
---@param client vim.lsp.Client
---@param feature string
function M.has(client, feature)
  local caps = client.server_capabilities or {}
  local es = caps.experimental and caps.experimental.eventSpec
  return type(es) == 'table' and es[feature] and true or false
end

return M
