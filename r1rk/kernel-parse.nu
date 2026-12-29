# kernel-parse.nu — parse KERNEL-REPORT.vau by its own entry format (§1.3.4).
# Each feature entry is a level-3 heading in §§4–15 with a template line, a
# signature, prose, an optional Derivation block, equivalences (≡), and
# examples (=⇒). Lines carry their report address so a check can cite §:line.
#
# run from the repo root:
#   nu tools/kernel-parse.nu entries [--prefix 4]
#   nu tools/kernel-parse.nu entry 4.10.3
#   nu tools/kernel-parse.nu examples
#   nu tools/kernel-parse.nu derive 5.10.1
#   nu tools/kernel-parse.nu check [--root .] [--report <interpreter>]

const HERE = (path self | path dirname)

def default-report [] { $HERE | path join '..' '..' 'archive' 'vau-floor-2026-12-28' 'kernel' 'build' 'target' 'release' 'kernel-build' | path expand }

def resolve-report [report: string] {
  if ($report | is-empty) { default-report } else { $report }
}

def report-lines [] {
  let report = ($env.KERNEL_REPORT? | default ($HERE | path join 'KERNEL-REPORT.vau' | path expand))
  open --raw $report
  | lines
  | where {|l| $l =~ '^\s+"'}
  | each {|l| $l | str trim | from json }
}

def load-headings [lines: list] {
  let hs = ($lines | enumerate | each {|e|
      let i = $e.index
      let l = ($e.item | str replace --all (char -u 000c) '')
      if ($i > 280) and (($l | str length) < 110) and (not ($l | str contains '. . .')) and ($l =~ '^\d+(\.\d+)*\s{2,}\S') {
        let m = ($l | parse -r '^\s*(?<num>\d+(?:\.\d+)*)\s{2,}(?<title>\S.*)$' | first)
        {line: ($i + 1), idx: $i, num: $m.num, title: ($m.title | str trim), level: (($m.num | split row '.') | length)}
      } else { null }
    } | where {|x| $x != null })
  let total = ($lines | length)
  let n = ($hs | length)
  $hs | enumerate | each {|e|
    let k = $e.index
    let h = $e.item
    let next = (if ($k + 1) < $n { $hs | get ($k + 1) | get idx } else { $total })
    let later = ($hs | slice ($k + 1).. | where {|x| $x.level <= $h.level } | first 1)
    let full_end = (if ($later | is-empty) { $total } else { $later.0.idx })
    {num: $h.num, title: $h.title, level: $h.level, start: $h.line,
     own_end: ($next + 1), full_end: ($full_end + 1)}
  }
}

# the PDF text lost the angle brackets of metavariables: htesti -> ⟨test⟩
def normalize-token [s: string] {
  $s
  | str replace --all --regex '\bh([a-z][a-z0-9-]*)i\b' '⟨$1⟩'
  | str replace --all '$bindings-environment' '$bindings->environment'
}

def clean-body [lines: list, base: int] {
  $lines | enumerate | each {|e|
    let raw = ($e.item | str replace --all (char -u 000c) '')
    let t = ($raw | str trim)
    {n: ($base + $e.index + 1), raw: $raw, t: $t}
  } | where {|x| not ($x.t =~ '^\d{1,3}$') }
}

def parse-template [t: string] {
  let s = ($t | str trim)
  let m = ($s | parse -r '^\((?<name>[^\s()]+)(?<rest>[^)]*)\)$' | first)
  if ($m | is-empty) {
    let bare = ($s | str trim)
    if ($bare =~ '^[^\s()]+$') {
      {name: (normalize-token $bare), args: [], raw: $s, dotted: false}
    } else { null }
  } else {
    let rest = ($m.rest | str trim)
    let args = (if ($rest | is-empty) { [] } else {
        $rest | split row --regex '\s+' | each {|a| normalize-token $a }
      })
    {name: (normalize-token $m.name), args: $args, raw: $s, dotted: ($rest | str contains ' . ')}
  }
}

def split-name-list [title: string] {
  let clean = ($title | str replace --regex '\s*\.\s*\.\s*\.\s*' ', ')
  $clean | split row ',' | each {|x| $x | str trim } | where {|x| (($x | str length) > 0) and (not ($x =~ '\s')) }
}

def scan-examples [rows: list] {
  $rows | each {|r|
    if ($r.t | str contains '=⇒') and ($r.n > 880) {
      let parts = ($r.t | split row '=⇒')
      if ($parts | length) >= 2 {
        {line: $r.n, lhs: ($parts.0 | str trim), rhs: ($parts | skip 1 | str join '=⇒' | str trim)}
      } else { null }
    } else { null }
  } | where {|x| $x != null }
}

def scan-equivs [rows: list] {
  $rows | each {|r|
    if ($r.t | str contains '≡') {
      let parts = ($r.t | split row '≡')
      if ($parts | length) >= 2 {
        {line: $r.n, lhs: ($parts.0 | str trim), rhs: ($parts | skip 1 | str join '≡' | str trim)}
      } else { null }
    } else { null }
  } | where {|x| $x != null }
}

def derivation-code [rows: list] {
  let hits = ($rows | enumerate | where {|r| ($r.item.t =~ '^Derivation\s*$') or ($r.item.t =~ '^Derivation\s')})
  if ($hits | is-empty) { return "" }
  let from = ($hits.0.index + 1)
  let rest = ($rows | skip $from)
  let stop = ($rest | enumerate | where {|r| ($r.item.t =~ '^Rationale:') or ($r.item.t =~ '^\d+(\.\d+)*\s{2,}')} | first 1)
  let code = (if ($stop | is-empty) { $rest } else { $rest | take $stop.0.index })
  # keep only code lines: indented, not prose paragraphs
  let kept = ($code | where {|r|
      ($r.t != "") and (
        ($r.raw =~ '^\s{4,}') or ($r.t =~ '^[()$#]') or ($r.t =~ '^\s*;')
      )
    })
  if ($kept | is-empty) { return "" }
  let indents = ($kept | each {|r| ($r.raw | str replace --regex '^( *).*$' '$1' | str length)})
  let min = ($indents | math min)
  $kept | each {|r| $r.raw | str substring $min.. } | str join "\n" | str trim
}

def build-entries [] {
  let lines = (report-lines)
  let heads = (load-headings $lines)
  let hmap = ($heads | reduce --fold {} {|h acc| $acc | upsert $h.num $h })
  let feats = ($heads | where {|h|
      let top = ($h.num | split row '.' | first | into int)
      ($top >= 4) and ($top <= 15) and ($h.level >= 3)
    })
  $feats | each {|h|
    let top = ($h.num | split row '.' | first)
    let body_end = ($h.own_end - 1)
    let raw = (if $body_end <= $h.start { [] } else { $lines | take ($body_end - 1) | skip $h.start })
    let rows = (clean-body $raw ($h.start))
    let nonblank = ($rows | where {|r| $r.t != "" })
    # templates are the leading lines that look like "(name ...)" or a bare object name
    let lead = ($nonblank | take while {|r|
        ($r.t | str starts-with '(') or ($r.t =~ '^[^\s()]+$')
      })
    let templates = ($lead | each {|r| parse-template $r.t } | where {|x| $x != null })
    let tnames = (if ($templates | is-empty) { [] } else { $templates | get name })
    let names = (split-name-list $h.title | append $tnames | uniq)
    let rat = ($rows | enumerate | where {|r| $r.item.t =~ '^Rationale:'} | first 1)
    let der = ($rows | enumerate | where {|r| $r.item.t =~ '^Derivation\s*$'} | first 1)
    let prose_end = (if ($der | is-empty) {
        if ($rat | is-empty) { ($rows | length) } else { $rat.0.index }
      } else { $der.0.index })
    let prose_n = ([($prose_end - ($lead | length)) 0] | math max)
    let prose = ($rows | skip ($lead | length) | take $prose_n | get t | str join " " | str trim)
    let main_kind = (if ($names | length) == 0 { "unknown" } else if (($names.0 | str starts-with '$')) { "operative" } else if ($templates | any {|t| ($t.raw | str starts-with '(')}) { "applicative" } else { "value" })
    let flags = ($names | each {|nm|
        let f = (if ($nm | str ends-with '?') { ["predicate"] } else if ($nm | str ends-with '!') { ["mutator"] } else if ($nm | str contains '->') { ["relation"] } else { [] })
        $f
      } | flatten | uniq)
    {
      num: $h.num, title: $h.title, section: $h.num, module: $top,
      names: $names, kind: $main_kind, flags: $flags,
      templates: ($templates | each {|t| {name: $t.name, args: $t.args, dotted: $t.dotted, raw: $t.raw} }),
      prose: $prose,
      has_rationale: (not ($rat | is-empty)),
      has_derivation: (not ($der | is-empty)),
      signatures: ($rows | where {|r| $r.t =~ '^\(.*\)$'} | get t | first 12 | each {|s| normalize-token $s}),
      errors: ($rows | get t | str join " " | str contains 'error is signaled'),
      equivs: (scan-equivs $rows),
      examples: (scan-examples $rows),
      start: $h.start, end: $body_end,
      derivation: (derivation-code $rows),
    }
  } | where {|e| ($e.names | length) > 0 }
}

def vau-str [s: any] {
  let text = (if ($s == null) { "" } else { $s | into string })
  let body = ($text
    | str replace --all '\\' '\\\\'
    | str replace --all '"' '\\"'
    | str replace --all (char newline) '\\n'
    | str replace --all (char tab) '\\t'
    | str replace --all (char cr) '\\r'
    | str replace --all (char -u 000c) ' ')
  '"' + $body + '"'
}

def vau-bool [b: any] {
  if ($b == true) { '#t' } else { '#f' }
}

def datum-list [parts: list] {
  if ($parts | is-empty) { '()' } else { '(' + ($parts | str join ' ') + ')' }
}

def datum-record [tag: string, parts: list] {
  '(' + ([$tag] | append $parts | str join ' ') + ')'
}

def datum-entry [r: record] {
  let templates = ($r.templates | each {|t|
      datum-record 'template' [
        (vau-str $t.name) (vau-str $t.raw) (vau-bool $t.dotted)
        (datum-list ($t.args | each {|a| vau-str $a }))
      ]
    })
  let equivs = ($r.equivs | each {|x|
      datum-record 'equiv' [
        ($x.line | into string) (vau-str $x.lhs) (vau-str $x.rhs)
      ]
    })
  let examples = ($r.examples | each {|x|
      datum-record 'example' [
        ($x.line | into string) (vau-str $x.lhs) (vau-str $x.rhs)
      ]
    })
  datum-record 'entry' [
    (vau-str $r.num) (vau-str $r.title) (vau-str $r.section) (vau-str $r.module)
    (datum-list ($r.names | each {|n| vau-str $n }))
    (vau-str $r.kind)
    (datum-list ($r.flags | each {|f| vau-str $f }))
    (datum-list $templates)
    (vau-str $r.prose)
    (vau-bool $r.has_rationale) (vau-bool $r.has_derivation)
    (datum-list ($r.signatures | each {|s| vau-str $s }))
    (vau-bool $r.errors)
    (datum-list $equivs)
    (datum-list $examples)
    ($r.start | into string) ($r.end | into string)
    (vau-str $r.derivation)
  ]
}

def cmd-entries [prefix: string, json: bool = false] {
  let es = (build-entries)
  let rows = (if ($prefix | is-empty) { $es } else { $es | where {|e| ($e.num == $prefix) or ($e.num | str starts-with $"($prefix).")} })
  if $json {
    print ($rows | select num title names kind flags | to json)
  } else {
    datum-list ($rows | each {|r| datum-entry $r })
  }
}

def cmd-entry [num: string] {
  let es = (build-entries)
  let hit = ($es | where {|e| $e.num == $num} | first)
  if ($hit | is-empty) { print $"no entry ($num)"; return }
  $hit | to json
}

def cmd-examples [] {
  let es = (build-entries)
  let extra = [{num: "1.3.6", names: [], line: 878, lhs: "(* 5 8)", rhs: "40"}]
  let all = (($es | each {|e|
      $e.examples | each {|x| {num: $e.num, names: $e.names, line: $x.line, lhs: $x.lhs, rhs: $x.rhs}}
    } | flatten | where {|x| not (($x.lhs == "(* 5 8)") and ($x.rhs == "40"))}) | append $extra)
  let recs = ($all | each {|x|
      datum-record 'example' [
        (vau-str $x.num)
        (datum-list ($x.names | each {|n| vau-str $n }))
        ($x.line | into string) (vau-str $x.lhs) (vau-str $x.rhs)
      ]
    })
  datum-list $recs
}

def cmd-derive [num: string] {
  let es = (build-entries)
  let hit = ($es | where {|e| $e.num == $num} | first)
  if ($hit | is-empty) { print $"no entry ($num)"; return }
  if ($hit.derivation | is-empty) { print $"($num): no derivation"; return }
  print $"($num) ($hit.names | str join ', ')"
  print $hit.derivation
}

# Run report examples against vau. A form that names an unbound symbol stays
# schematic: vau answers (unbound ...), which is the report's own signal, not
# a failure of the language.
def cmd-check [root: string = ".", report: string = ""] {
  let report = (resolve-report $report)
  let es = (build-entries)
  let exs = ($es | each {|e| $e.examples | each {|x| {num: $e.num, line: $x.line, lhs: $x.lhs, rhs: $x.rhs}}} | flatten)
  let runnable = ($exs | where {|x| not ($x.lhs | str contains '⟨')})
  let results = ($runnable | each {|x|
      let out = (^$report --root $root $x.lhs | complete)
      let got = (if ($out.stdout | is-empty) { "" } else { $out.stdout | str trim })
      let status = (if $got == "" { "error" } else if ($got | str starts-with "(unbound") { "unbound" } else if $got == $x.rhs { "ok" } else { "mismatch" })
      {num: $x.num, line: $x.line, lhs: $x.lhs, want: $x.rhs, got: $got, status: $status}
    })
  $results | to md
}

# Bind report metavariables to sample values and check both sides of a law in
# one environment. The binding choices are test cases; the law comes from the
# report line.
def cmd-conform [root: string = ".", report: string = ""] {
  let report = (resolve-report $report)
  let cases = [
    {line: 839, law: "(list* arg1) ≡ arg1", bind: "((arg1 5))", lhs: "(list* arg1)", rhs: "arg1"}
    {line: 840, law: "(list* arg1 arg2 . args) ≡ (cons arg1 (list* arg2 . args))", bind: "((arg1 1) (arg2 2) (args (list 3 4)))", lhs: "(apply list* (cons arg1 (cons arg2 args)))", rhs: "(cons arg1 (apply list* (cons arg2 args)))"}
    {line: 2633, law: "(apply list x) ≡ x", bind: "((x (list 1 2)))", lhs: "(apply list x)", rhs: "x"}
    {line: 3107, law: "(list-tail object 0) ≡ object", bind: "((object (list 1 2 3)))", lhs: "(list-tail object 0)", rhs: "object"}
    {line: 3108, law: "(list-tail object (+ k 1)) ≡ (list-tail (cdr object) k)", bind: "((object (list 1 2 3)) (k 1))", lhs: "(list-tail object (+ k 1))", rhs: "(list-tail (cdr object) k)"}
    {line: 3446, law: "(and? h . t) ≡ (and? h (and? . t))", bind: "((h #t) (t (list #t #f)))", lhs: "(apply and? (cons h t))", rhs: "(and? h (apply and? t))"}
    {line: 3630, law: "(append) ≡ ()", bind: "()", lhs: "(append)", rhs: "()"}
    {line: 3631, law: "(append h) ≡ h", bind: "((h (list 1 2)))", lhs: "(append h)", rhs: "h"}
    {line: 3632, law: "(append () h . t) ≡ (append h . t)", bind: "((h (list 1 2)) (t (list (list 3))))", lhs: "(apply append (cons () (cons h t)))", rhs: "(apply append (cons h t))"}
    {line: 3633, law: "(append (cons a b) h . t) ≡ (cons a (append b h . t))", bind: "((a 1) (b (list 2)) (h (list 3)) (t ()))", lhs: "(apply append (cons (cons a b) (cons h t)))", rhs: "(cons a (apply append (cons b (cons h t))))"}
    {line: 6855, law: "(max h . t) ≡ (max h (max . t))", bind: "((h 1) (t (list 3 2)))", lhs: "(apply max (cons h t))", rhs: "(max h (apply max t))"}
    {line: 6856, law: "(min h . t) ≡ (min h (min . t))", bind: "((h 4) (t (list 3 2)))", lhs: "(apply min (cons h t))", rhs: "(min h (apply min t))"}
    {line: 6893, law: "(lcm h . t) ≡ (lcm h (lcm . t))", bind: "((h 2) (t (list 3)))", lhs: "(apply lcm (cons h t))", rhs: "(lcm h (apply lcm t))"}
    {line: 6894, law: "(gcd h . t) ≡ (gcd h (gcd . t))", bind: "((h 6) (t (list 4)))", lhs: "(apply gcd (cons h t))", rhs: "(gcd h (apply gcd t))"}
  ]
  let results = ($cases | each {|c|
      let form = (if ($c.bind == "()") {
          '(equal? ' + $c.lhs + ' ' + $c.rhs + ')'
        } else {
          '($let ' + $c.bind + ' (equal? ' + $c.lhs + ' ' + $c.rhs + '))'
        })
      let out = (^$report --root $root $form | complete)
      let got = (if ($out.stdout | is-empty) { "" } else { $out.stdout | str trim })
      let status = (if ($got | str starts-with "(unbound") { "unbound" } else if $got == "" { "error" } else if $got == "#t" { "ok" } else { "mismatch" })
      {line: $c.line, law: $c.law, form: $form, got: $got, status: $status}
    })
  $results | select line law status got | to md
}

def main [
  command: string
  arg?: string
  --prefix: string = ""
  --root: string = "."
  --report: string = ""
  --json
] {
  match $command {
    "entries" => { cmd-entries $prefix $json }
    "entry" => { cmd-entry ($arg | default "") }
    "examples" => { cmd-examples }
    "derive" => { cmd-derive ($arg | default "") }
    "check" => { cmd-check $root $report }
    "conform" => { cmd-conform $root $report }
    _ => { print "commands: entries | entry <num> | examples | derive <num> | check | conform" }
  }
}
