-- A theme for vimsapp. Turn the plugin on, then choose it with :colo theme-example/evergreen
--
-- To make your own, copy this folder to ~/.config/vimsapp/plugins/ under a new name, use the
-- same name in plugin.json, and change the colours. All are written as #rrggbb. What you leave
-- out comes from the theme named in base.

vimsapp.theme("evergreen", {
  base = "nord",

  bg = "#1b2420", -- behind the messages and the lists
  panel = "#161d1a", -- the bar at the top
  bar = "#26332d", -- the status bar
  fg = "#dde7df", -- text
  dim = "#93a79a", -- times and hints
  faint = "#4d6156",
  border = "#35463d",

  active = "#7fc8a0", -- titles, and what is selected
  sel_bg = "#35463d",
  open_bg = "#212c27", -- the open chat in the list
  me = "#a8d18d", -- your name
  unread = "#e8b86d",
  warn = "#e8b86d",
  search = "#d79bb0",

  mode_fg = "#161d1a", -- text on the colours below
  modes = {
    NORMAL = "#7fc8a0",
    INSERT = "#a8d18d",
    COMMAND = "#e8b86d",
    SEARCH = "#d79bb0",
    THEME = "#7fb4c8",
  },

  -- the names of other people
  nicks = { "#7fb4c8", "#e8b86d", "#d79bb0", "#7fc8a0", "#d98f7a", "#b3a6d9" },
})
