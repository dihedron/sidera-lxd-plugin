#!/bin/sh
# Tries the packages in a throwaway container, as root: the plugin is refused
# without sidera, installed and pinned in a project, upgraded without a change
# to that project, and removed. /p holds the packages of sidera and of two
# versions of the plugin, and the binary of the older one's archive:
#
#   docker run --rm -v DIR:/p:ro debian:13 sh /p/try-packages.sh SIDERA OLD NEW
set -eu
sidera=$1 old=$2 new=$3
one() { # version
  case $(command -v apt-get || command -v dnf || command -v apk) in
  *apt-get) apt-get install -y /p/sidera-lxd-plugin_"$1"_linux_amd64.deb ;;
  *dnf) dnf install -y --nogpgcheck /p/sidera-lxd-plugin_"$1"_linux_amd64.rpm ;;
  *apk) apk add --allow-untrusted /p/sidera-lxd-plugin_"$1"_linux_amd64.apk ;;
  esac
}
if one "$old" >/tmp/l 2>&1; then echo "BAD: installed without sidera"; exit 1; else echo "refused without sidera: $(grep -i 'depends\|nothing provides\|required by\|no such' /tmp/l | head -1)"; fi
case $(command -v apt-get || command -v dnf || command -v apk) in
*apt-get) apt-get install -y /p/sidera_"$sidera"_linux_amd64.deb ;;
*dnf) dnf install -y --nogpgcheck /p/sidera_"$sidera"_linux_amd64.rpm ;;
*apk) apk add --allow-untrusted /p/sidera_"$sidera"_linux_amd64.apk ;;
esac >/tmp/l 2>&1 || { cat /tmp/l; exit 1; }
one "$old" >/tmp/l 2>&1 || { cat /tmp/l; exit 1; }
mkdir -p /w && cd /w && : >sidera.lock
sidera plugin list | grep packaged
sidera plugin install lxd
[ "$(sha256sum </p/sidera-lxd | cut -c1-64)" = "$(sha256sum <"$(find /root/.local/share/sidera -name sidera-plugin-lxd)" | cut -c1-64)" ] && echo "same binary as the archive"
one "$new" >/tmp/l 2>&1 || { cat /tmp/l; exit 1; }
find /usr/lib/sidera/plugins -name 'sidera*' | sort | tr '\n' ' '; echo
sidera plugin list
sidera plugin install lxd | head -1
case $(command -v apt-get || command -v dnf || command -v apk) in
*apt-get) apt-get remove -y sidera-lxd-plugin ;; *dnf) dnf remove -y sidera-lxd-plugin ;; *apk) apk del sidera-lxd-plugin ;;
esac >/dev/null 2>&1
ls /usr/lib/sidera/plugins 2>/dev/null || true
sidera plugin list | grep lxd
sidera operation list | grep -c '^lxd'
