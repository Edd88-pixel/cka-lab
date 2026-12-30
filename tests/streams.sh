#!/bin/bash
# Double de flux uniquement pour les essais de signaux sans serveur.
case "$1" in
 version) echo '{"clientVersion":{"gitVersion":"v1.37.4"}}';;
 completion) echo '_kubectl() { :; }';;
 get|logs|port-forward)
   echo "flux-$1"
   exec sleep 90;;
 exec) test -t 0 && echo "exec-tty"; exec cat;;
 *) echo 'erreur attendue' >&2; exit 19;;
esac
