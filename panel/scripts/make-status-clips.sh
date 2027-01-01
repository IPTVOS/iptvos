#!/usr/bin/env bash
# Builds the standard status clips (internal/statusclip/clips/*.ts): what a
# player shows instead of an error when a line expired, is blocked, has too
# many devices, is not allowed here, the channel is offline, or maintenance runs.
# ONLY=<kind> makes one of them.
#
# Needs ffmpeg with drawtext and the DejaVu fonts, e.g. inside a load balancer:
#   docker compose exec -T vm-lb1 bash -s < scripts/make-status-clips.sh
# then copy /tmp/status-clips/*.ts to internal/statusclip/clips/.
#
# 10 s, 1280x720, H.264 + silent AAC in MPEG-TS (plays in every IPTV app).
set -euo pipefail
out=${OUT:-/tmp/status-clips}
mkdir -p "$out"
font=/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf
bold=/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf

# kind | accent | title en | sub en | title de | sub de | title tr | sub tr
clips=(
  "expired|#f59e0b|Your subscription has expired|Please renew it in your customer area.|Ihr Abonnement ist abgelaufen|Bitte verlängern Sie es im Kundenbereich.|Aboneliğinizin süresi doldu|Lütfen müşteri alanınızdan yenileyin."
  "banned|#ef4444|Your line is blocked|Please contact support.|Ihre Line ist gesperrt|Bitte wenden Sie sich an den Support.|Hattınız engellendi|Lütfen destek ile iletişime geçin."
  "limit|#f59e0b|Too many devices at once|Stop playback on another device, or add more screens.|Zu viele Geräte gleichzeitig|Beenden Sie die Wiedergabe auf einem anderen Gerät oder buchen Sie weitere Bildschirme.|Aynı anda çok fazla cihaz|Başka bir cihazda oynatmayı durdurun veya ekran ekleyin."
  "blocked|#ef4444|Not available here|Your line cannot be used from this connection or with this app.|Hier nicht verfügbar|Ihre Line kann über diese Verbindung oder mit dieser App nicht genutzt werden.|Burada kullanılamaz|Hattınız bu bağlantıdan veya bu uygulamayla kullanılamaz."
  "offline|#3b82f6|This channel is currently offline|We are working on it – please try again in a few minutes.|Dieser Kanal ist gerade nicht verfügbar|Wir arbeiten daran – bitte versuchen Sie es in ein paar Minuten erneut.|Bu kanal şu anda yayında değil|Üzerinde çalışıyoruz – lütfen birkaç dakika sonra tekrar deneyin."
  "maintenance|#3b82f6|Maintenance in progress|We will be back soon – the channel starts again by itself.|Wartungsarbeiten|Wir sind bald zurück – der Kanal startet dann von selbst wieder.|Bakım çalışması|Kısa süre sonra döneceğiz – kanal kendiliğinden yeniden başlar."
)

tmp=$(mktemp -d)
for c in "${clips[@]}"; do
  IFS='|' read -r kind accent t1 s1 t2 s2 t3 s3 <<<"$c"
  [ -z "${ONLY:-}" ] || [ "$ONLY" = "$kind" ] || continue
  # texts through files: no escaping of quotes, colons or umlauts
  printf '%s' "$t1" >"$tmp/t1"; printf '%s' "$s1" >"$tmp/s1"
  printf '%s' "$t2" >"$tmp/t2"; printf '%s' "$s2" >"$tmp/s2"
  printf '%s' "$t3" >"$tmp/t3"; printf '%s' "$s3" >"$tmp/s3"
  vf="drawbox=x=(iw-160)/2:y=150:w=160:h=6:color=${accent}:t=fill"
  vf+=",drawtext=fontfile=$bold:textfile=$tmp/t1:fontcolor=white:fontsize=58:x=(w-tw)/2:y=200"
  vf+=",drawtext=fontfile=$font:textfile=$tmp/s1:fontcolor=0xC9D1DC:fontsize=30:x=(w-tw)/2:y=285"
  vf+=",drawtext=fontfile=$bold:textfile=$tmp/t2:fontcolor=0xE6EAF0:fontsize=36:x=(w-tw)/2:y=400"
  vf+=",drawtext=fontfile=$font:textfile=$tmp/s2:fontcolor=0x9AA4B2:fontsize=24:x=(w-tw)/2:y=452"
  vf+=",drawtext=fontfile=$bold:textfile=$tmp/t3:fontcolor=0xE6EAF0:fontsize=36:x=(w-tw)/2:y=535"
  vf+=",drawtext=fontfile=$font:textfile=$tmp/s3:fontcolor=0x9AA4B2:fontsize=24:x=(w-tw)/2:y=587"
  ffmpeg -hide_banner -loglevel error -y \
    -f lavfi -i "color=c=0x0b1220:s=1280x720:r=25:d=10" \
    -f lavfi -i "anullsrc=r=48000:cl=stereo" \
    -vf "$vf" -t 10 \
    -c:v libx264 -preset veryslow -tune stillimage -profile:v main -pix_fmt yuv420p -g 50 -bf 0 -crf 28 \
    -c:a aac -b:a 32k -shortest \
    -mpegts_flags +resend_headers -f mpegts "$out/$kind.ts"
  echo "$kind: $(stat -c %s "$out/$kind.ts") bytes"
done
rm -rf "$tmp"
