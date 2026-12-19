-- Claudy Replay Buffer Uploader for OBS Studio (macOS)
-- Uploads saved Replay Buffer clips asynchronously with automatic retries without blocking OBS.

obs = obslua

local cfg_url = "https://files.example.com/api/upload"
local cfg_token = ""
local cfg_use_viewer_url = false
local cfg_delete_local = false

local function shell_quote(str)
    return "'" .. tostring(str):gsub("'", "'\\''") .. "'"
end

function script_description()
    return [[
<h3>Claudy Replay Uploader (macOS)</h3>
<p>Uploads saved OBS Replay Buffer videos in the background to Claudy (<code>/api/upload</code>) with automatic retries, copies the short link to the clipboard, shows a macOS notification, and optionally removes the local file only after a verified upload.</p>
]]
end

function script_properties()
    local props = obs.obs_properties_create()
    obs.obs_properties_add_text(props, "upload_url", "Upload Endpoint URL", obs.OBS_TEXT_DEFAULT)
    obs.obs_properties_add_text(props, "upload_token", "X-Upload-Token (or Claudy API Token)", obs.OBS_TEXT_PASSWORD)
    obs.obs_properties_add_bool(props, "use_viewer_url", "Copy Viewer Page URL (/{id}) instead of direct URL (/{id}.{ext})")
    obs.obs_properties_add_bool(props, "delete_local", "Delete local replay file after confirmed upload")
    return props
end

function script_defaults(settings)
    obs.obs_data_set_default_string(settings, "upload_url", "https://files.example.com/api/upload")
    obs.obs_data_set_default_string(settings, "upload_token", "")
    obs.obs_data_set_default_bool(settings, "use_viewer_url", false)
    obs.obs_data_set_default_bool(settings, "delete_local", false)
end

function script_update(settings)
    cfg_url = obs.obs_data_get_string(settings, "upload_url")
    cfg_token = obs.obs_data_get_string(settings, "upload_token")
    cfg_use_viewer_url = obs.obs_data_get_bool(settings, "use_viewer_url")
    cfg_delete_local = obs.obs_data_get_bool(settings, "delete_local")
end

local function upload_replay_async(filepath)
    if not filepath or filepath == "" then
        obs.script_log(obs.LOG_WARNING, "[Claudy] Empty replay file path")
        return
    end
    if cfg_url == "" or cfg_token == "" then
        obs.script_log(obs.LOG_WARNING, "[Claudy] Upload URL or token is not configured")
        return
    end

    local field = cfg_use_viewer_url and "view_url" or "url"
    local del_flag = cfg_delete_local and "1" or "0"

    local tmp_script = string.format("/tmp/claudy_obs_%d_%d.sh", os.time(), math.random(100000, 999999))
    -- Pre-create with 0700 under umask 077 so the file is never world-readable when UPLOAD_TOKEN is written.
    os.execute(string.format("umask 077 && install -m 700 /dev/null %s", shell_quote(tmp_script)))
    local f, err = io.open(tmp_script, "w")
    if not f then
        obs.script_log(obs.LOG_ERROR, "[Claudy] Failed to create helper script: " .. tostring(err))
        return
    end

    local body = table.concat({
        "#!/bin/bash",
        "set -uo pipefail",
        "umask 077",
        "SCRIPT_SELF=" .. shell_quote(tmp_script),
        "trap 'rm -f \"$SCRIPT_SELF\" \"${RESP_FILE:-}\" \"${HDR_FILE:-}\"' EXIT",
        "FILE_PATH=" .. shell_quote(filepath),
        "UPLOAD_URL=" .. shell_quote(cfg_url),
        "UPLOAD_TOKEN=" .. shell_quote(cfg_token),
        "URL_FIELD=" .. shell_quote(field),
        "DELETE_LOCAL=" .. shell_quote(del_flag),
        "",
        "notify() {",
        "  /usr/bin/osascript -e \"display notification \\\"$1\\\" with title \\\"Claudy\\\"\" >/dev/null 2>&1 || true",
        "}",
        "",
        "if [ ! -f \"$FILE_PATH\" ]; then",
        "  notify \"Replay file not found\"",
        "  exit 1",
        "fi",
        "",
        "RESP_FILE=$(mktemp /tmp/claudy_resp.XXXXXX)",
        "HDR_FILE=$(mktemp /tmp/claudy_hdr.XXXXXX)",
        "printf 'header = \"X-Upload-Token: %s\"\\n' \"$UPLOAD_TOKEN\" > \"$HDR_FILE\"",
        "",
        "HTTP_CODE='000'",
        "for ATTEMPT in 1 2 3; do",
        "  HTTP_CODE=$(/usr/bin/curl -sS -o \"$RESP_FILE\" -w '%{http_code}' \\",
        "    --config \"$HDR_FILE\" \\",
        "    -F \"file=@${FILE_PATH}\" \\",
        "    \"$UPLOAD_URL\" 2>/dev/null || echo '000')",
        "  if [ \"$HTTP_CODE\" -ge 200 ] && [ \"$HTTP_CODE\" -lt 300 ]; then",
        "    break",
        "  fi",
        "  if [ \"$HTTP_CODE\" -ge 400 ] && [ \"$HTTP_CODE\" -lt 500 ] && [ \"$HTTP_CODE\" -ne 429 ]; then",
        "    break",
        "  fi",
        "  sleep $((ATTEMPT * 2))",
        "done",
        "",
        "if [ \"$HTTP_CODE\" -lt 200 ] || [ \"$HTTP_CODE\" -ge 300 ]; then",
        "  notify \"Upload failed (HTTP ${HTTP_CODE})\"",
        "  exit 1",
        "fi",
        "",
        "PARSED_URL=$(/usr/bin/osascript -l JavaScript -e '",
        "  ObjC.import(\"Foundation\");",
        "  function run(argv) {",
        "    var data = $.NSData.dataWithContentsOfFile(argv[0]);",
        "    if (!data) return \"\";",
        "    var str = ObjC.unwrap($.NSString.alloc.initWithDataEncoding(data, $.NSUTF8StringEncoding));",
        "    var json = JSON.parse(str);",
        "    return json[argv[1]] || json.url || \"\";",
        "  }",
        "' \"$RESP_FILE\" \"$URL_FIELD\" 2>/dev/null || true)",
        "",
        "if [ -z \"$PARSED_URL\" ]; then",
        "  notify \"Upload succeeded, but response URL could not be parsed\"",
        "  exit 1",
        "fi",
        "",
        "printf '%s' \"$PARSED_URL\" | /usr/bin/pbcopy",
        "",
        "if [ \"$DELETE_LOCAL\" = \"1\" ]; then",
        "  rm -f -- \"$FILE_PATH\"",
        "  notify \"Uploaded, copied to clipboard & removed local file\"",
        "else",
        "  notify \"Uploaded & short link copied to clipboard\"",
        "fi",
    }, "\n") .. "\n"

    f:write(body)
    f:close()

    local cmd = string.format("chmod 700 %s && nohup %s >/dev/null 2>&1 &", shell_quote(tmp_script), shell_quote(tmp_script))
    os.execute(cmd)
    obs.script_log(obs.LOG_INFO, "[Claudy] Started background upload for: " .. filepath)
end

local function on_frontend_event(event)
    if event == obs.OBS_FRONTEND_EVENT_REPLAY_BUFFER_SAVED then
        local last_replay = obs.obs_frontend_get_last_replay()
        if last_replay and last_replay ~= "" then
            upload_replay_async(last_replay)
        end
    end
end

function script_load(settings)
    obs.obs_frontend_add_event_callback(on_frontend_event)
end
