#!/bin/sh
# Compare two summaries produced from the same Git release and environment.
set -eu
test "$#" -eq 2 || { echo "usage: sh scripts/compare-git-tests.sh baseline.tsv candidate.tsv" >&2; exit 2; }
test -s "$1" && test -s "$2" || exit 2
LC_ALL=C awk -F '\t' '
 function regression(msg) {print $1 ": " msg; bad++}
 function malformed(){invalid=1;print "invalid summary: " FILENAME " row " FNR > "/dev/stderr";exit 2}
 FNR==1 {
   if ($0!="script\texit\ttotal\tsuccess\tfailed\tskipped\tbroken\tfixed") malformed()
   next
 }
 {
   if (NF!=8 || $1!~/^t[0-9][0-9][0-9][0-9]-[a-zA-Z0-9._-]+[.]sh$/ || $2!~/^[0-9]+$/) malformed()
   for (i=3;i<=8;i++) if (($3=="-" && $i!="-") || ($3!="-" && $i!~/^[0-9]+$/)) malformed()
   if ($3!="-" && $3+0!=$4+$5+$6+$7+$8) malformed()
 }
 NR==FNR {
   if ($1 in status) malformed()
   status[$1]=$2; passed[$1]=$4; failed[$1]=$5; known[$1]=$3!="-"; count++
   next
 }
 {
   if (seen[$1]++) malformed()
   if (!($1 in status)) {print $1 ": new script"; extra++;next}
   if (status[$1]==0 && $2!=0) regression("exit changed from 0 to " $2)
   else if ($2!=status[$1] && ($2==124 || $2==137)) regression("timeout")
   else if (known[$1] && $3=="-") regression("missing counters")
   else if (known[$1] && ($5+0>failed[$1]+0 || $4+0<passed[$1]+0)) regression("success " passed[$1] " -> " $4 ", failed " failed[$1] " -> " $5)
   else if (status[$1]!=0 && $2==0) improved++
 }
 END {
   if (invalid || !count) exit 2
   for (k in status) if (!(k in seen)) {print k ": missing script"; bad++}
   printf "%d baseline scripts, %d regressions, %d newly successful, %d new scripts\n",count,bad,improved,extra
   if (bad) exit 1
 }
' "$1" "$2"
