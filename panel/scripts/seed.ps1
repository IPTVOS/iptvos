# Seeds the demo stream (Big Buck Bunny HLS) and a test user via the admin API.
# Usage: .\scripts\seed.ps1 [-Panel http://127.0.0.1:8080] [-Token admin-dev-token]
param(
    [string]$Panel = "http://127.0.0.1:8080",
    [string]$Token = $(if ($env:ADMIN_TOKEN) { $env:ADMIN_TOKEN } else { "admin-dev-token" })
)
$ErrorActionPreference = "Stop"
$headers = @{ Authorization = "Bearer $Token" }

function Invoke-Admin($path, $body) {
    try {
        Invoke-RestMethod -Method Post -Uri "$Panel$path" -Headers $headers `
            -ContentType "application/json" -Body ($body | ConvertTo-Json -Compress)
    } catch {
        Write-Warning "$path -> $($_.ErrorDetails.Message)"
    }
}

Write-Host "Creating stream..."
Invoke-Admin "/api/admin/streams" @{
    name        = "Big Buck Bunny"
    stream_slug = "bigbuckbunny"
    source_url  = "https://test-streams.mux.dev/x36xhzz/url_0/193039199_mp4_h264_aac_hd_7.m3u8"
    stream_type = "live"
    category    = "Demo"
} | Format-List

Write-Host "Creating user..."
Invoke-Admin "/api/admin/lines" @{
    username        = "testuser"
    password        = "testpass"
    max_connections = 1
    exp_days        = 30
    lang_preference = "en"
} | Format-List

Write-Host "M3U:        $Panel/get.php?username=testuser&password=testpass&type=m3u_plus&output=ts"
Write-Host "Web player: $Panel/"
