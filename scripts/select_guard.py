"""Heuristic symbolic rule (prototype of a [C] fact): a cited blocking operation is 'guarded' if it is, or sits
inside, a select statement that also has a case receiving from a done/ctx/stop/closing channel, or a default case."""
import re

DONE = re.compile(r'case\s+(\w+\s*:?=\s*)?<-\s*[\w.()\[\]]*(Done\(\)|done|stop|quit|clos|ctx|shutdown|exit|cancel)', re.I)


def indent(l):
    return len(l) - len(l.lstrip('\t'))


def guarded(L, ln):
    if not (1 <= ln <= len(L)):
        return False
    ind = indent(L[ln - 1])
    line = L[ln - 1].strip()
    # fixed 2026-11-25 (witness for etcd endpoints_impl.go:169): only the select line itself or one of its case
    # headers is guarded; an operation nested inside a case body is NOT protected by the select's other cases.
    if not (re.search(r'\bselect\s*\{', L[ln - 1]) or line.startswith("case ")):
        return False
    if re.search(r'\bselect\s*\{', L[ln - 1]):
        start = ln
    else:
        start = None
        for i in range(ln - 1, max(0, ln - 60), -1):
            l = L[i - 1]
            if indent(l) <= ind and re.search(r'\bselect\s*\{', l):
                start = i
                break
            if indent(l) < ind and (l.lstrip().startswith('func') or l.lstrip().startswith('for ')):
                if l.lstrip().startswith('func'):
                    return False
        if start is None:
            return False
    si = indent(L[start - 1])
    for j in range(start, min(len(L), start + 80)):
        lj = L[j]
        if indent(lj) == si and lj.strip() == '}':
            break
        if indent(lj) == si and (DONE.search(lj) or lj.strip() == 'default:'):
            return True
    return False
