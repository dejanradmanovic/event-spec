-- The event-spec language server: what `event-spec validate` reports, completion and hover in
-- an Event Spec workspace's event specs, sources, destinations and event-spec.yaml.
-- https://event-spec.io/docs/cli/lsp

---@type vim.lsp.Config
return {
  cmd = { 'event-spec', 'lsp' },
  filetypes = { 'yaml' },
  -- Only in a workspace: the nearest folder, from the file's up, with an event-spec.yaml.
  root_dir = function(bufnr, on_dir)
    if vim.bo[bufnr].buftype ~= '' then
      return
    end
    local root = vim.fs.root(bufnr, 'event-spec.yaml')
    if root then
      on_dir(root)
    end
  end,
}
