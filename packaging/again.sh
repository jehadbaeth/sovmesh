#!/bin/bash
# again.sh COMMAND...: up to three tries. The servers with the build tools of
# Kotlin sometimes give no answer. A real fault only shows a little later.
for wait in 20 60 0; do "$@" && exit; r=$?; [ $wait = 0 ] || { echo "that failed, again in $wait s"; sleep $wait; }; done
exit $r
