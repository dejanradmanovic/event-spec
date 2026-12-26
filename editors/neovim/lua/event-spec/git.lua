-- A file's state in git, for which version can be deleted: one never committed hasn't been
-- released. It runs the git CLI, so it needs no plugin.
local M = {}

--- "uncommitted" for a file git has never committed, "changed" for one changed since the last
--- commit, else nil, as when the file isn't in a repository or git isn't installed.
---@param path string
---@return string?
function M.state(path)
  if vim.fn.executable('git') ~= 1 then
    return nil
  end
  local dir = vim.fs.dirname(path)
  local ok, result = pcall(function()
    return vim
      .system({ 'git', 'status', '--porcelain=v1', '--untracked-files=all', '--', vim.fs.basename(path) }, {
        cwd = dir,
        text = true,
      })
      :wait(5000)
  end)
  if not ok or result.code ~= 0 then
    return nil
  end
  local code = (result.stdout or ''):sub(1, 2)
  if code == '??' or code:sub(1, 1) == 'A' then
    return 'uncommitted'
  elseif code ~= '' then
    return 'changed'
  end
end

--- The state of a file: URI, as model.versions takes it.
---@param uri string
---@return string?
function M.uri_state(uri)
  if type(uri) ~= 'string' or not uri:match('^file:') then
    return nil
  end
  return M.state(vim.uri_to_fname(uri))
end

return M
