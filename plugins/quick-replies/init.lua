-- Quick replies: ;name in a message becomes a text you saved.
--
-- Write your texts in ~/.config/vimsapp/plugin-settings/quick-replies.json, for example:
--
--   { "replies": { "omw": "On my way!", "addr": "12 Example Street" } }
--
-- A name has letters a-z, digits, - and _. Changes to the file count from the next message on.
-- When you press Enter, vimsapp shows the full text first. Enter again sends it.

local function replies()
  local all = vimsapp.settings().replies
  if type(all) ~= "table" then
    return {}
  end
  return all
end

-- It needs messages.read, because it sees what you write before you send it.
vimsapp.on("draft", function(text)
  if not text:find(";", 1, true) then
    return
  end
  local all = replies()
  -- only at the start of a word, so that a link with a ; in it stays as it is
  local out = (" " .. text):gsub("(%s);([%w_-]+)", function(space, name)
    if type(all[name]) == "string" then
      return space .. all[name]
    end
    -- returning nothing leaves an unknown name alone
  end)
  return out:sub(2)
end)

vimsapp.command("replies", "list your quick replies", function()
  local names = {}
  for name, text in pairs(replies()) do
    if type(text) == "string" and name:find("^[%w_-]+$") then
      names[#names + 1] = ";" .. name
    end
  end
  if #names == 0 then
    vimsapp.say("none yet: add some to plugin-settings/quick-replies.json")
    return
  end
  table.sort(names)
  vimsapp.say(table.concat(names, "  "))
end)
