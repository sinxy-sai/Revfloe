#!/bin/sh
# Read only the script name, exit status and numeric test-lib counters.
# A dash means the script stopped before writing its count file.
set -eu
test "$#" -eq 1 || { echo "usage: sh scripts/summarize-git-tests.sh /path/to/run.XXXXXXXX" >&2; exit 2; }
cd "$1"
export LC_ALL=C
test -s results.tsv
awk '
 BEGIN {
   OFS="\t"
   print "script","exit","total","success","failed","skipped","broken","fixed"
 }
 NF!=2 || $1!~/^t[0-9][0-9][0-9][0-9]-[a-zA-Z0-9._-]+[.]sh$/ || $2!~/^[0-9]+$/ || seen[$1]++ { exit 2 }
 {
   script=$1
   status=$2
   tag=script
   sub(/[.]sh$/,"",tag)
   file="work/test-results/" tag ".counts"
   for (k in counts) delete counts[k]
   while ((getline line < file)>0) {
     if (split(line,a," ")==2 && a[2]~/^[0-9]+$/) counts[a[1]]=a[2]
   }
   close(file)
   if (!("total" in counts && "success" in counts && "failed" in counts && "broken" in counts && "fixed" in counts)) {
     print script,status,"-","-","-","-","-","-"
     next
   }
   skip=counts["total"]-counts["success"]-counts["failed"]-counts["broken"]-counts["fixed"]
   if (skip<0) exit 2
   print script,status,counts["total"],counts["success"],counts["failed"],skip,counts["broken"],counts["fixed"]
 }
' results.tsv
