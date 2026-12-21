#!/bin/bash
# shellcheck disable=SC2034,SC2154 # sourced by usb.sh with dynamically scoped flasher locals
# Test the real flasher's chunking, prompts, offsets and verification with files.
# No raw USB calls are permitted in this worker.
set_board target
ONLINE=1
mode=flash
ensure_online() { :; }
check_panel() { :; }
aml_raw() { exit 90; }
aml_ok() {
    case "$1:$3" in
        mwrite:mem) cp "$2" /tmp/ram ;;
        mwrite:store) cp "$2" "/tmp/$4.bin" ;;
        mread:*) cp "/tmp/$3.bin" "$6" ;;
        *) die "unexpected simulated USB operation" ;;
    esac
}
bulk() {
    case "$1" in
        "nand erase "*) truncate -s 256M /tmp/nand ;;
        "nand write "*)
            set -- $1
            dd if=/tmp/ram of=/tmp/nand bs=2048 seek=$(($4/2048)) conv=notrunc status=none ;;
        "setenv "*|saveenv) : ;;
        *) die "unknown operation" ;;
    esac
}
read_big_from_flash() {
    dd if=/tmp/nand of="$3" bs=2048 skip=$(($1/2048)) count=$(($2/2048)) status=none
}
item_save_env() {
    printf '%s\n' "ba=$bootargs" 'ka=setenv bootargs ${ba}' \
        "kb=nand read $DTB_ADDR $DTB_OFF $dread" "kc=nand read $KERNEL_ADDR $KERNEL_OFF $kread" \
        "kd=booti $KERNEL_ADDR - $DTB_ADDR" 'bootcmd=run ka kb kc kd' 'bootdelay=5' >target/env.txt
}
capture_env() { echo "bootcmd=run storeboot" >"$1"; }
flash
restore
touch complete
echo "Simulated image and five-partition rollback verified"
