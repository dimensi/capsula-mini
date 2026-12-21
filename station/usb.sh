#!/bin/bash
# shellcheck disable=SC2154 # with_ubi belongs to the pinned item_flash
# Entry point inside the pinned Debian USB container. No shell from the board.
set -euo pipefail
umask 077
cd /job
trap 'chown -R "$OWNER" /job' EXIT
(cd /vendor && sha256sum --status -c /station/vendor.sha256)
export UPDATE=/vendor/update BOARDS=/job BOARD=target STOCK=/none FW_ALPINE=/none
export IMAGE=/image/Image DTB=/image/vk-mini-a113x.dtb ROOTFS_UBI=/image/rootfs.ubi
export BAD_PEB_FILE=/tmp/empty
touch "$BAD_PEB_FILE"
mkdir target
touch target/config
sed '/^preflight$/,$d' /vendor/flasher.sh >/tmp/api.sh
source /tmp/api.sh
preflight
success=0
dialog() {
    case "$*" in
        *--gauge*) cat >/dev/null ;;
        --infobox*) : ;;
        '--title Что нужно для прошивки --msgbox '*) : ;;
        '--yesno Записать во флешь:'*) [[ $mode == flash && $with_ubi == 1 ]] ;;
        '--yesno Оставить возможность прервать загрузку?'*) return 0 ;;
        '--defaultno --yesno Включить earlycon?'*) return 1 ;;
        '--title Прошито --msgbox '*) success=1 ;;
        '--yesno Перезагрузить плату?'*) return 1 ;; # read back first
        *) die "Unexpected flasher dialog. See private session.log" ;;
    esac
}
# A write may never silently move on to the next device on reconnect.
ensure_online() {
    [[ $(lsusb -d 1b8e: | cut -d: -f1) == "$port" && -n $port ]] || die "USB changed"
    identified "$(aml_raw identify 7)" || die "connection lost"
}
check_panel() {
    bulk "i2c dev 2" >/dev/null
    [[ -n $(i2c_peek 0x3c 0x00) && -z $(i2c_peek 0x34 0x00) &&
       -n $(i2c_peek 0x15 0xff) && $(i2c_peek 0x29 0x92) == 0x71 ]] ||
        die "unsupported panel or sensor"
}
read_part() {
    local part=$1 to=$2
    aml_ok mread store "$part" normal "$(readable_size "$part")" "$to" >/dev/null ||
        [[ $part == data && -s $to ]]
}
backup() {
    python3 /station/guard.py initial target/env.txt /vendor/reference.json
    check_panel
    mkdir -p "$STOCK_DUMP"
    for p in $VENDOR_PARTS; do
        read_part "$p" "$STOCK_DUMP/$p.bin"
    done
    for p in $RSV_AREAS; do
        read_big_from_flash "${RSV_OFF[$p]}" "${RSV_SIZE[$p]}" "$STOCK_DUMP/rsv-$p.bin" "$p"
    done
    full_raw_dump "$STOCK_DUMP/nand-full.raw.bin"
    # A short data read is valid only if it repeats byte for byte.
    for p in boot_a boot_b system_a system_b data; do
        read_part "$p" /tmp/recheck
        compare "$STOCK_DUMP/$p.bin" /tmp/recheck
    done
    capture_env /tmp/final
    python3 /station/guard.py initial /tmp/final /vendor/reference.json
    compare target/env.txt /tmp/final
}
compare() {
    [[ $(sha256sum < "$1") == "$(sha256sum < "$2")" ]] || die "readback failed"
}
check_flash() {
    local size
    size=$(stat -c%s "$1")
    read_big_from_flash "$2" "$(((size+2047)/2048*2048))" /tmp/verify check
    head -c "$size" /tmp/verify >/tmp/payload
    compare "$1" /tmp/payload
}
flash() {
    check_panel
    (cd /image && sha256sum --status -c SHA256SUMS)
    touch started
    item_flash || [[ $success == 1 ]]
    [[ $success == 1 && $ONLINE == 1 ]] || die "incomplete flash"
    check_flash "$IMAGE" "$KERNEL_OFF"
    check_flash "$DTB" "$DTB_OFF"
    check_flash "$ROOTFS_UBI" "$UBI_OFF"
}
restore() {
    # Same five partitions as the vendor's stock restore. Never write reserved areas.
    for p in boot_a boot_b system_a system_b data; do
        ensure_online
        aml_ok mwrite "/original/dump/stock/$p.bin" store "$p" normal >/dev/null
        read_part "$p" /tmp/recheck
        compare "/original/dump/stock/$p.bin" /tmp/recheck
    done
    bulk "setenv bootcmd 'run storeboot'" >/dev/null
    bulk "saveenv" >/dev/null
    capture_env /tmp/restored
    grep -qx 'bootcmd=run storeboot' /tmp/restored
}
mode=$1
if [[ $mode == simulate ]]; then
    # Separate container with no USB mapping. Never calls connect.
    [[ ! -e /dev/bus/usb ]] || exit 1
    source /station/simulate.sh
    exit
fi
[[ $mode == backup || $mode == flash || $mode == restore ]] || exit 2
connect
port=$(lsusb -d 1b8e: | cut -d: -f1)
[[ -n $port && $port != *$'\n'* ]] || die "expected one Amlogic USB device"
ensure_online
capture_env target/env.txt
if [[ $mode == backup ]]; then
    backup
else
    read_big_from_flash "${RSV_OFF[keys]}" "${RSV_SIZE[keys]}" /tmp/keys keys
    python3 /station/guard.py "$mode" /original/manifest.json target/env.txt /tmp/keys
    ensure_online
    "$mode"
    ensure_online
    reboot_board
fi
touch complete
