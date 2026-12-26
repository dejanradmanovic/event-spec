-- :checkhealth event-spec
local M = {}

function M.check()
  local health = vim.health
  health.start('Event Spec')

  if vim.fn.has('nvim-0.11') == 1 then
    health.ok('Neovim ' .. tostring(vim.version()))
  else
    health.error('Neovim 0.11 or later is needed, for vim.lsp.config')
  end

  local exe = require('event-spec').executable()
  local path = vim.fn.exepath(exe)
  if path == '' then
    health.error(exe .. ' not found', {
      'Install event-spec: https://event-spec.io/docs/getting-started/installation',
      "Or set its path: require('event-spec').setup({ path = '/path/to/event-spec' })",
    })
  else
    local ok, result = pcall(function()
      return vim.system({ path, '--version' }, { text = true }):wait(5000)
    end)
    local version = ok and result.code == 0 and vim.trim(result.stdout) or 'its version unknown'
    health.ok(path .. ': ' .. version)
  end

  if vim.fn.executable('git') == 1 then
    health.ok('git, to tell which versions have never been committed')
  else
    health.warn('git not found: a version is deletable only while it is a draft in a local registry')
  end

  local root = require('event-spec.workspace').root()
  if not root then
    health.info('Not in a workspace: no event-spec.yaml in ' .. vim.fn.getcwd() .. ' or above')
    return
  end
  health.ok('Workspace: ' .. root)
  local client = require('event-spec.workspace').running(root)
  if client then
    health.ok('Language server running (client ' .. client.id .. ')')
  else
    health.info('Language server not running yet: it starts when you open a YAML file of the workspace')
  end
end

return M
