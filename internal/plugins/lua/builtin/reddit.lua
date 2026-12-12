-- reddit.lua: turn /r/<subreddit> URLs into Reddit's RSS endpoint.
--
-- Reddit exposes RSS for any subreddit by appending ".rss" to the
-- listing URL. The plugin extracts the subreddit name for a friendlier
-- title; everything else falls back to the raw URL on a miss.

return {
  name = "reddit",
  priority = 50,

  can_handle = function(url)
    return regex.match("^https?://(?:www[.])?reddit[.]com/r/", string.lower(url)) ~= nil
  end,

  enhance = function(url)
    local path, suffix = string.match(url, "^([^?#]*)(.*)$")
    path = string.gsub(path, "/+$", "")
    local subreddit = string.match(path, "/r/([^/.]+)") or "unknown"
    if string.sub(string.lower(path), -4) ~= ".rss" then
      path = path .. ".rss"
    end

    return {
      feed_url    = path .. suffix,
      title       = "Reddit - r/" .. subreddit,
      description = "Posts from r/" .. subreddit .. " subreddit",
      metadata    = { subreddit = subreddit },
    }
  end,
}
