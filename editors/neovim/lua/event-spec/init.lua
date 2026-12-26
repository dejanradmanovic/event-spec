-- Event Spec for Neovim: the event-spec language server, and commands for what the editor can
-- show of the workspace. Everything comes from the server, so this stays a thin client.
local M = {}

---@class event-spec.Config
---@field path? string The event-spec executable. Default: event-spec on PATH.
M.config = {}

local enabled = false

--- Sets the options, and enables the language server. The plugin calls it with none when it
--- loads, so calling it is needed only to change them.
---@param opts? event-spec.Config
function M.setup(opts)
  M.config = vim.tbl_deep_extend('force', M.config, opts or {})
  vim.lsp.config('event_spec', {
    cmd = { M.executable(), 'lsp' },
    handlers = {
      -- The catalog may have changed: a file saved, a file made, a pull or a publish.
      ['event-spec/catalogChanged'] = function()
        require('event-spec.workspace').forget()
        vim.api.nvim_exec_autocmds('User', { pattern = 'EventSpecCatalogChanged', modeline = false })
      end,
    },
  })
  if not enabled then
    enabled = true
    vim.lsp.enable('event_spec')
  end
end

--- The event-spec executable to run.
---@return string
function M.executable()
  return M.config.path or vim.g.event_spec_path or 'event-spec'
end

return M
