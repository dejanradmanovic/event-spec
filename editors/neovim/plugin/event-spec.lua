-- Event Spec: the language server for an Event Spec workspace's YAML files, and :EventSpec.
if vim.g.loaded_event_spec then
  return
end
vim.g.loaded_event_spec = true

if vim.fn.has('nvim-0.11') ~= 1 then
  vim.notify_once('Event Spec needs Neovim 0.11 or later', vim.log.levels.WARN)
  return
end

require('event-spec').setup()

vim.api.nvim_create_user_command('EventSpec', function(opts)
  require('event-spec.commands').run(opts)
end, {
  nargs = '*',
  desc = 'Event Spec: events, sources, destinations, new, validate, generate, pull, publish',
  complete = function(lead, line)
    return require('event-spec.commands').complete(lead, line)
  end,
})

local group = vim.api.nvim_create_augroup('event-spec', { clear = true })

-- A registry item with no file, opened from a picker or with :edit event-spec://…
-- A pattern without a slash would match only the name's last part.
vim.api.nvim_create_autocmd('BufReadCmd', {
  group = group,
  pattern = 'event-spec://*',
  callback = function(args)
    require('event-spec.document').read(args.buf, args.match)
  end,
})

-- Files may have changed outside Neovim, such as after a git checkout or a shell command: the
-- language servers check the workspace again. Neovim tells a server only of files it watches.
vim.api.nvim_create_autocmd({ 'FocusGained', 'ShellCmdPost', 'TermLeave' }, {
  group = group,
  callback = function()
    if #vim.lsp.get_clients({ name = 'event_spec' }) > 0 then
      require('event-spec.workspace').files_changed()
    end
  end,
})
