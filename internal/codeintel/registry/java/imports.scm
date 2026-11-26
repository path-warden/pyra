; Import bindings for Java. Authored for Pyra from the tree-sitter-java
; grammar's node types; no third-party query file was copied.

; import a.b.C; / import static a.b.C.m;
(import_declaration (scoped_identifier) @import.qualified)

; import a.b.*;
(import_declaration (scoped_identifier) @import.wildcard (asterisk))
