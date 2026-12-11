# halOS recovery shell (halos recovery shell): the system's shell settings, then an idle end.
# TMOUT is this shell's own (not exported), so scripts run from it keep reads without a limit.
[ -r /etc/profile ] && . /etc/profile
[ -r /etc/bashrc ] && . /etc/bashrc
TMOUT=900
