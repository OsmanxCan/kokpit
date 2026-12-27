#!/usr/bin/env bash
# Google Play'e yükleme anahtarını oluşturur ve android/key.properties dosyasını yazar.
# Anahtar deponun dışında durur; ikisi de asla commit edilmez.
set -euo pipefail
cd "$(dirname "$0")"

key="${1:-$HOME/kokpit-anahtar/yukleme.jks}"
props="android/key.properties"

if [ -e "$key" ] || [ -e "$props" ]; then
  echo "Anahtar zaten var ($key veya $props). Üzerine yazmıyorum." >&2
  exit 1
fi

tool="$(command -v keytool || true)"
for d in "${JAVA_HOME:-}" "$HOME/android-studio/jbr" /opt/android-studio/jbr /snap/android-studio/current/jbr /usr/lib/jvm/*; do
  [ -n "$tool" ] && break
  if [ -x "$d/bin/keytool" ]; then tool="$d/bin/keytool"; fi
done
if [ -z "$tool" ]; then
  echo "keytool bulunamadı. Kur: sudo apt install openjdk-17-jre-headless" >&2
  exit 1
fi

IFS= read -rsp "Anahtar için şifre (en az 8 karakter): " pass; echo
IFS= read -rsp "Bir daha: " again; echo
[ "$pass" = "$again" ] || { echo "Şifreler aynı değil." >&2; exit 1; }
[ "${#pass}" -ge 8 ] || { echo "Şifre çok kısa: ${#pass} karakter girdin, en az 8 olmalı." >&2; exit 1; }
if [ -n "$(printf %s "$pass" | LC_ALL=C tr -d '!-~')" ]; then
  echo "Şifrede boşluk veya Türkçe harf (ç, ğ, ı, ö, ş, ü, İ) var. Bunların yerine başka karakter kullan." >&2
  exit 1
fi

umask 077
mkdir -p "$(dirname "$key")"
KOKPIT_PASS="$pass" "$tool" -genkeypair -keystore "$key" -storetype PKCS12 -alias yukleme \
  -keyalg RSA -keysize 4096 -validity 10000 -dname "CN=Kokpit Mobil" \
  -storepass:env KOKPIT_PASS -keypass:env KOKPIT_PASS
# A backslash is an escape character in .properties files.
escaped="${pass//\\/\\\\}"
cat > "$props" <<PROPS
storeFile=$key
storePassword=$escaped
keyAlias=yukleme
keyPassword=$escaped
PROPS

echo
echo "Hazır: $key"
echo "Bu dosyayı ve şifreyi başka bir yere de yedekle (USB bellek, şifre yöneticisi)."
