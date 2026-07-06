; Variables and constants declared anywhere inside the function or macro body
; node supplied to FindVariableDeclarations.
(declaration_stmt [(declaration) (const_declaration)] @local)
(var_stmt (var_declaration) @local)

; Variables and constants declared at the top level of a function body
(func_definition
  body: (macro_func_body
    (compound_stmt
      (declaration_stmt [(declaration) (const_declaration)] @local))))

; Variables and constants in plain nested blocks: { { int x; } }
(func_definition
  body: (macro_func_body
    (compound_stmt
      (compound_stmt
        (declaration_stmt [(declaration) (const_declaration)] @local)))))

; Variables and constants declared inside nested blocks (1 level deep):
; while, for, foreach, if, do, defer, etc.
(func_definition
  body: (macro_func_body
    (compound_stmt
      (_
        (compound_stmt
          (declaration_stmt [(declaration) (const_declaration)] @local))))))

; Variables and constants in else blocks (1 level deep):
; else_part is a child of if_stmt, not matched by the _ > compound_stmt pattern
(func_definition
  body: (macro_func_body
    (compound_stmt
      (if_stmt
        (else_part
          body: (compound_stmt
            (declaration_stmt [(declaration) (const_declaration)] @local)))))))

; Variables and constants declared inside switch/case/default (1 level):
(func_definition
  body: (macro_func_body
    (compound_stmt
      (switch_stmt
        (switch_body
          (case_stmt
            (declaration_stmt [(declaration) (const_declaration)] @local)))))))

(func_definition
  body: (macro_func_body
    (compound_stmt
      (switch_stmt
        (switch_body
          (default_stmt
            (declaration_stmt [(declaration) (const_declaration)] @local)))))))

; Variables and constants declared inside nested blocks (2 levels deep):
(func_definition
  body: (macro_func_body
    (compound_stmt
      (_
        (compound_stmt
          (_
            (compound_stmt
              (declaration_stmt [(declaration) (const_declaration)] @local))))))))

; Variables and constants in else blocks (2 levels deep):
(func_definition
  body: (macro_func_body
    (compound_stmt
      (_
        (compound_stmt
          (if_stmt
            (else_part
              body: (compound_stmt
                (declaration_stmt [(declaration) (const_declaration)] @local)))))))))

; Variables and constants inside switch within nested blocks (2 levels):
(func_definition
  body: (macro_func_body
    (compound_stmt
      (_
        (compound_stmt
          (switch_stmt
            (switch_body
              (case_stmt
                (declaration_stmt [(declaration) (const_declaration)] @local)))))))))

(func_definition
  body: (macro_func_body
    (compound_stmt
      (_
        (compound_stmt
          (switch_stmt
            (switch_body
              (default_stmt
                (declaration_stmt [(declaration) (const_declaration)] @local)))))))))

; Variables and constants declared inside nested blocks (3 levels deep):
(func_definition
  body: (macro_func_body
    (compound_stmt
      (_
        (compound_stmt
          (_
            (compound_stmt
              (_
                (compound_stmt
                  (declaration_stmt [(declaration) (const_declaration)] @local))))))))))
