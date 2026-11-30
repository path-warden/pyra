; Bash inclusions (OKF-GRGF6NN9NVWE REQ-1201, design 3.11): `source FILE` and
; `. FILE` whose first argument is a literal path, written as a bare word, a
; single-quoted string, or a double-quoted string. A path built from a
; variable or a command substitution, such as `source "$X"`, is dynamic and
; is not captured, so it is never resolved.

(command
  name: (command_name (word) @_cmd)
  .
  argument: (word) @import.module
  (#any-of? @_cmd "source" ".")
  (#not-match? @import.module "[$`]"))

(command
  name: (command_name (word) @_cmd)
  .
  argument: (raw_string) @import.module
  (#any-of? @_cmd "source" "."))

(command
  name: (command_name (word) @_cmd)
  .
  argument: (string) @import.module
  (#any-of? @_cmd "source" ".")
  (#not-match? @import.module "[$`]"))
