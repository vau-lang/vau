# sources.awk - write source files as vau data: one list of (line ...) strings
# per file, the shape KERNEL-REPORT.vau already has.
#   awk -f sources.awk core-lines=core-self.vau self-lines=self.vau
BEGIN {
  for (i = 1; i < ARGC; i++) {
    at = index(ARGV[i], "="); name = substr(ARGV[i], 1, at - 1); file = substr(ARGV[i], at + 1)
    print "($define! " name " ($quote ("
    while ((got = (getline line < file)) > 0) {
      gsub(/\\/, "\\\\", line); gsub(/"/, "\\\"", line); print "\"" line "\""
    }
    if (got < 0) { print "sources.awk: cannot read " file > "/dev/stderr"; exit 1 }
    print ")))"
  }
  exit 0
}
