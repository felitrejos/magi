#!/bin/sh
instructions=$1
shift
instructions=$instructions awk 'BEGIN {
  for (c = 1; c < 32; c++) code[sprintf("%c", c)] = sprintf("\\u%04x", c)
  code["\\"] = "\\\\"
  code["\""] = "\\\""
}
function quote(s, out) {
  while (match(s, /[\001-\037"\\]/)) {
    out = out substr(s, 1, RSTART - 1) code[substr(s, RSTART, 1)]
    s = substr(s, RSTART + 1)
  }
  return "{\"type\":\"text\",\"text\":\"" out s "\"}"
}
{ text = text (NR > 1 ? "\n" : "") $0 }
END {
  blocks = quote(text)
  if (ENVIRON["instructions"] != "") blocks = blocks "," quote(ENVIRON["instructions"])
  print "{\"event\":\"user\",\"message\":{\"content\":[" blocks "]}}"
}' | exec "$@"
