#!/bin/bash
# shellcheck disable=SC2034 # code and fw are read by the scripts that source this file
# Sourced by tests/iso-install.sh and tests/iso-boot.sh: UEFI firmware with Secure Boot on and
# Microsoft's keys enrolled, from Ubuntu's ovmf (GitHub's runners) or Fedora's edk2-ovmf (the
# owner's self-hosted runner, scripts/runner-setup.sh). ovmf_setup <vars file> sets $code (the
# read-only firmware) and $fw (the format of both), and copies a fresh variable store to the file.
ovmf_setup() {
  if [ -e /usr/share/OVMF/OVMF_CODE_4M.secboot.fd ] && [ -e /usr/share/OVMF/OVMF_VARS_4M.ms.fd ]; then
    code=/usr/share/OVMF/OVMF_CODE_4M.secboot.fd fw=raw
    cp /usr/share/OVMF/OVMF_VARS_4M.ms.fd "$1"
  elif [ -e /usr/share/edk2/ovmf/OVMF_CODE_4M.secboot.qcow2 ] && [ -e /usr/share/edk2/ovmf/OVMF_VARS_4M.secboot.qcow2 ]; then
    # Fedora's 30-edk2-ovmf-4m-qcow2-x64-sb-enrolled.json pairs these two: "MS certs enrolled".
    code=/usr/share/edk2/ovmf/OVMF_CODE_4M.secboot.qcow2 fw=qcow2
    cp /usr/share/edk2/ovmf/OVMF_VARS_4M.secboot.qcow2 "$1"
  else
    echo "no Secure Boot UEFI firmware found (Ubuntu: ovmf, Fedora: edk2-ovmf)" >&2
    return 1
  fi
}
