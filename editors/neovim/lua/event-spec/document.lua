-- A registry item with no file in the workspace, such as an event in a git registry's cache or
-- on a server, opens as a read-only buffer named by its event-spec: URI, with the text the
-- language server gives.
local M = {}

-- The workspace each URI was opened from: the URI doesn't say.
local roots = {}

---@param uri string
---@param root string?
function M.remember(uri, root)
  roots[uri] = root
end

--- Fills buf, named uri, with the item's YAML. The plugin calls it on BufReadCmd.
---@param buf integer
---@param uri string
function M.read(buf, uri)
  vim.bo[buf].buftype = 'nofile'
  vim.bo[buf].swapfile = false
  vim.bo[buf].bufhidden = 'hide'
  local root = roots[uri]
  if root then
    vim.b[buf].event_spec_root = root
  end
  local workspace = require('event-spec.workspace')
  root = root or workspace.root()
  if not root then
    vim.notify('Event Spec: not in a workspace, so ' .. uri .. " can't be read", vim.log.levels.ERROR)
    return
  end
  workspace.client(root, function(client)
    client:request('event-spec/document', { uri = uri }, function(err, result)
      if not vim.api.nvim_buf_is_valid(buf) then
        return
      end
      if err or type(result) ~= 'table' then
        vim.notify('Event Spec: ' .. (err and err.message or "couldn't read " .. uri), vim.log.levels.ERROR)
        return
      end
      local text = (result.text or ''):gsub('\r\n', '\n'):gsub('\n$', '')
      vim.bo[buf].modifiable = true
      vim.api.nvim_buf_set_lines(buf, 0, -1, false, vim.split(text, '\n', { plain = true }))
      vim.bo[buf].modifiable = false
      vim.bo[buf].readonly = true
      vim.bo[buf].modified = false
      vim.bo[buf].filetype = 'yaml'
    end)
  end)
end

return M
