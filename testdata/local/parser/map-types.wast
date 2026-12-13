;; Local-only tests: map types cross Go and component boundaries as lists of
;; (key, value) tuples, are named like other compound types and compare by
;; their key and value types.
;; Each expectation was checked against wasm-tools 1.264.0.

;; --- A map result reaches Go in the order the component wrote it, duplicates
;; included.

(component
  (core module $M
    (memory (export "mem") 1)
    (data (i32.const 64) "abbb")
    (data (i32.const 0)
      "\40\00\00\00\01\00\00\00\07\00\00\00"
      "\41\00\00\00\02\00\00\00\09\00\00\00"
      "\41\00\00\00\02\00\00\00\0b\00\00\00")
    (data (i32.const 48) "\00\00\00\00\03\00\00\00")
    (func (export "get") (result i32) (i32.const 48))
    (func (export "empty") (result i32) (i32.const 56)))
  (core instance $m (instantiate $M))
  (func (export "get") (result (map string u32))
    (canon lift (core func $m "get") (memory (core memory $m "mem"))))
  (func (export "empty") (result (map string u32))
    (canon lift (core func $m "empty") (memory (core memory $m "mem")))))

(assert_return (invoke "get")
  (list.const
    (tuple.const (str.const "a") (u32.const 7))
    (tuple.const (str.const "bb") (u32.const 9))
    (tuple.const (str.const "bb") (u32.const 11))))
(assert_return (invoke "empty") (list.const))

;; --- A map of a record is named through the record's name.

(component
  (type $rec (record (field "x" u32)))
  (import "i" (instance $i
    (alias outer 1 $rec (type $x))
    (export "n" (instance $n (alias outer 1 $x (type $y)) (export "x" (type (eq $y)))))
    (alias export $n "x" (type $z))
    (type $m (map string $z))
    (export "a" (type (eq $m)))))
  (alias export $i "a" (type $a))
  (type $l (list $a)))

(assert_invalid
  (component
    (type $rec (record (field "x" u32)))
    (import "i" (instance $i
      (alias outer 1 $rec (type $x))
      (type $m (map string $x))
      (export "a" (type (eq $m))))))
  "instance not valid to be used as import")

;; --- Maps match by key and value type, and never match a list of tuples.

(component
  (component $c
    (core module $m
      (memory (export "mem") 1)
      (func (export "f") (param i32 i32))
      (func (export "realloc") (param i32 i32 i32 i32) (result i32) (i32.const 0)))
    (core instance $i (instantiate $m))
    (func (export "f") (param "m" (map string u32))
      (canon lift (core func $i "f") (memory (core memory $i "mem")) (realloc (core func $i "realloc")))))
  (component $need
    (import "f" (func (param "m" (map string u32)))))
  (instance $ci (instantiate $c))
  (instance (instantiate $need (with "f" (func $ci "f")))))

(assert_invalid
  (component
    (component $c
      (core module $m
        (memory (export "mem") 1)
        (func (export "f") (param i32 i32))
        (func (export "realloc") (param i32 i32 i32 i32) (result i32) (i32.const 0)))
      (core instance $i (instantiate $m))
      (func (export "f") (param "m" (map string u64))
        (canon lift (core func $i "f") (memory (core memory $i "mem")) (realloc (core func $i "realloc")))))
    (component $need
      (import "f" (func (param "m" (map string u32)))))
    (instance $ci (instantiate $c))
    (instance (instantiate $need (with "f" (func $ci "f")))))
  "type mismatch")

(assert_invalid
  (component
    (component $c
      (core module $m
        (memory (export "mem") 1)
        (func (export "f") (param i32 i32))
        (func (export "realloc") (param i32 i32 i32 i32) (result i32) (i32.const 0)))
      (core instance $i (instantiate $m))
      (func (export "f") (param "m" (map u8 u32))
        (canon lift (core func $i "f") (memory (core memory $i "mem")) (realloc (core func $i "realloc")))))
    (component $need
      (import "f" (func (param "m" (map string u32)))))
    (instance $ci (instantiate $c))
    (instance (instantiate $need (with "f" (func $ci "f")))))
  "type mismatch")

(assert_invalid
  (component
    (component $c
      (core module $m
        (memory (export "mem") 1)
        (func (export "f") (param i32 i32))
        (func (export "realloc") (param i32 i32 i32 i32) (result i32) (i32.const 0)))
      (core instance $i (instantiate $m))
      (func (export "f") (param "m" (list (tuple string u32)))
        (canon lift (core func $i "f") (memory (core memory $i "mem")) (realloc (core func $i "realloc")))))
    (component $need
      (import "f" (func (param "m" (map string u32)))))
    (instance $ci (instantiate $c))
    (instance (instantiate $need (with "f" (func $ci "f")))))
  "type mismatch")

;; --- Instantiating a component rewrites the map types it exports in terms of
;; the types its imports were given.

(component
  (component $c
    (import "i" (instance $i
      (type $rec (record (field "x" u32)))
      (export "t" (type $t (eq $rec)))))
    (alias export $i "t" (type $t))
    (type $m (map string $t))
    (export "m" (type $m)))
  (type $rec2 (record (field "x" u32)))
  (export $e "rec" (type $rec2))
  (instance $arg (export "t" (type $e)))
  (instance $ci (instantiate $c (with "i" (instance $arg))))
  (alias export $ci "m" (type $cm))
  (component $need
    (import "r" (type $r (eq $e)))
    (type $want (map string $r))
    (import "m" (type (eq $want))))
  (instance (instantiate $need (with "r" (type $e)) (with "m" (type $cm)))))
