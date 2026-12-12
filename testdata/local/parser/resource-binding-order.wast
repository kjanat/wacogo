;; Local-only tests: what a component leaves open is known from its type and bound
;; before anything is compared, so it doesn't matter what names it first.
;; Each expectation was checked against wasm-tools 1.264.0 and wasmtime 50.0.1.

;; a resource bound by a later import than the one naming it isn't possible to
;; write, but an instance's nested resource is bound before its sibling's func
(component
  (component $wrap
    (import "i" (instance $i
      (export "n" (instance $n (export "r" (type $r (sub resource)))))
      (alias export $n "r" (type $r2))
      (type $o (own $r2))
      (export "o" (type (eq $o)))))
    (component $child
      (import "i" (instance
        (export "n" (instance $n (export "r" (type (sub resource)))))
        (alias export $n "r" (type $r2))
        (type $o (own $r2))
        (export "o" (type (eq $o))))))
    (instance (instantiate $child (with "i" (instance $i))))))

;; an open resource is still held to what it was bound to
(assert_invalid
  (component
    (component $wrap
      (import "p" (type $p (sub resource)))
      (import "q" (type $q (sub resource)))
      (component $c
        (import "a" (type $a (sub resource)))
        (import "b" (type (eq $a))))
      (instance (instantiate $c (with "a" (type $p)) (with "b" (type $q))))))
  "resource types are not the same")
