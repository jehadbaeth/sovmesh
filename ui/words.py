#!/usr/bin/env python3
"""Compares the texts in the code with the language files in ui/res/lang.

ui/words.py         tells what is missing, too much or wrong, and fails then
ui/words.py --add   also writes the missing texts into the files, without a
                    translation, and drops those that nobody uses any more
"""
import glob, os, re, sys

os.chdir(os.path.dirname(os.path.abspath(__file__)) + "/..")
APPS = sorted(glob.glob("ui/src/**/*.kt", recursive=True) + glob.glob("desktop/src/main/**/*.kt", recursive=True) + glob.glob("android/app/src/main/**/*.kt", recursive=True))
ENGINE = sorted(f for f in glob.glob("engine/*.go") + glob.glob("mobile/*.go") if not f.endswith("_test.go"))
FORMS = {"de": 2, "ar": 6}
HOLE = re.compile(r"%(?:(\d)\$)?[sdqvw]")

# Messages between programs, or for people who read logs. They stay English.
TECHNICAL = re.compile(
    r"bad (key|port|request|secret|device|user)|^unknown|netsh|netstack|^pipe|\.json|wintun|^%s( %s)?: %w|^(rule|route|default route|device|interface) |cannot use interface|^setting up"
    r"|too many offers|new offer|for us|another result|newer question|news for the hub|key is in use|store the secret|use the secret|an icon|kind of picture|not a port$|address of the mesh$"
    r"|list of names|beginning of our part|CAP_NET|^the (filters|packet filter|firewall of the kernel|name of our|interface)|other server|asked for version|has no file|list of the update|answer is too long"
    r"|please say|please give|^stopped$|only the hub asks|key file|this (right|works only|can only)|only on the hub|be set on the hub|cannot be limited|there twice|too many rules|port or a range|-remove|past$"
    r"|only the hub can|bring|place where it stopped|ask first|hub is in no|another program has replaced|there is no interface|^network interface|is not a normal folder|belongs to another user|IPv6 cannot be stopped|^it is being replaced$")

def literals(s):
    """Every text of a Kotlin file: where it begins and ends, and its pieces. A piece in a tuple is code."""
    out, i = [], 0
    while i < len(s):
        if s.startswith("//", i): i = (s.find("\n", i) + 1) or len(s)
        elif s.startswith("/*", i): i = s.index("*/", i) + 2
        elif s.startswith('"""', i):
            i = s.index('"""', i + 3) + 3
            while s[i : i + 1] == '"': i += 1
        elif s[i] == "'": i = s.index("'", i + (3 if s[i + 1] == "\\" else 1)) + 1
        elif s[i] == '"': i = literal(s, i, out)
        else: i += 1
    return out

def literal(s, i, out):
    start, i, text, pieces = i, i + 1, "", []
    while s[i] != '"':
        if s[i] == "\\": text += s[i : i + 2]; i += 2
        elif s.startswith("${", i) or s[i] == "$" and (s[i + 1].isalpha()):
            pieces.append(text); text = ""
            j = i + 1
            if s[j] == "{":
                deep = 0
                while True:
                    if s[j] == '"': j = literal(s, j, out); continue
                    deep += {"{": 1, "}": -1}.get(s[j], 0)
                    j += 1
                    if deep == 0: break
            else:
                while s[j].isalnum(): j += 1
            pieces.append((s[i:j],)); i = j
        else: text += s[i]; i += 1
    out.append((start, i + 1, [p for p in pieces + [text] if p]))
    return i + 1

def plain(s): return s.replace('\\"', '"').replace("\\n", "\n").replace("\\$", "$").replace("\\\\", "\\")

def texts():
    """What needs a translation: text -> (plural or None, where)."""
    all, wrong = {}, []
    def add(id, many, where):
        if id not in all or many: all[id] = (many, where)
    for f in APPS:
        s, one = open(f, encoding="utf-8").read(), None
        for a, b, pieces in sorted(literals(s)):
            where = f"{os.path.basename(f)}:{s.count(chr(10), 0, a) + 1}"
            call = re.search(r"\b(t|tn|mark|ServiceError)\((if \([^\"]*\) )?$", s[:a])
            text = plain("".join("%s" if isinstance(p, tuple) else p for p in pieces))
            if one and s[one[0] : a] == ", ": add(one[1], text, where); one = None; continue
            one = None
            if call and call[1] == "tn": one = (b, text)
            elif call and call[1] == "ServiceError": add(text, None, where)
            elif call:
                if any(isinstance(p, tuple) for p in pieces): wrong.append(f"{where}: a text for t() cannot have a $ in it: {text}")
                add(text, None, where)
    for f in ENGINE:
        s = open(f, encoding="utf-8").read()
        if f.endswith("check.go"): s = s[: s.index("// report is a text")]
        found = r'(?:errors\.New|fmt\.Errorf|http\.Error|tell)\((?:w, )?"((?:[^"\\]|\\.)*)"'
        if f.endswith("check.go"): found = r'"((?:[^"\\\n]|\\.)*)"'
        if f.endswith(("update.go", "manage.go")): found += r'|fmt\.Sprintf\("((?:[^"\\]|\\.)*)"'
        for m in re.finditer(found, s):
            text = plain(next((g for g in m.groups()[::-1] if g), ""))
            if f.endswith("check.go") and " " not in text.strip(): continue
            if re.search("[a-z]{3}", text) and not TECHNICAL.search(text): add(text.strip(), None, f"{os.path.basename(f)}")
        for m in re.finditer(r'const needsRoot = "(.*)"', s): add(m[1], None, os.path.basename(f))
    return all, wrong

def read(f):
    """A language file: text -> its forms."""
    out, last = {}, None
    for line in open(f, encoding="utf-8"):
        m = re.match(r'(\S*)\s*"(.*)"$', line)
        if not m or line[0] == "#": continue
        word, s = m[1], plain(m[2])
        if word == "msgid": id = s; out[id] = [None]
        elif word == "msgid_plural": out[id][0] = s
        elif word.startswith("msgstr"): out[id].append(s)
        elif len(out[id]) > 1: out[id][-1] += s
        else: raise SystemExit(f"{f}: please keep a msgid on one line: {id}")
        last = word
    return out

def quoted(s): return '"' + s.replace("\\", "\\\\").replace('"', '\\"').replace("\n", "\\n") + '"'

def write(f, head, all, have):
    with open(f, "w", encoding="utf-8") as o:
        o.write(head)
        for id, (many, where) in all.items():
            forms = have.get(id, [None])[1:]
            o.write(f"\n#: {where.split(':')[0]}\nmsgid {quoted(id)}\n")
            if many is None: o.write(f"msgstr {quoted(forms[0] if forms else '')}\n")
            else:
                o.write(f"msgid_plural {quoted(many)}\n")
                n = FORMS[os.path.basename(f)[:-3]]
                for i in range(n): o.write(f"msgstr[{i}] {quoted(forms[i] if i < len(forms) else '')}\n")

def holes(s): return sorted(h[1] or str(i + 1) for i, h in enumerate(HOLE.finditer(s)))

def main():
    all, wrong = texts()
    for lang, n in FORMS.items():
        f = f"ui/res/lang/{lang}.po"
        have = read(f)
        if "--add" in sys.argv: write(f, open(f, encoding="utf-8").read().split("\n\n#:")[0].rstrip() + "\n", all, have)
        for id, (many, where) in all.items():
            forms = have.get(id, [None])
            if len(forms) != (n if many else 1) + 1 or forms[0] != many or "" in forms[1:]: wrong.append(f"{lang}: {where}: no translation: {id}")
            elif many is None and holes(forms[1]) != holes(id): wrong.append(f"{lang}: the places for names and numbers differ: {id}")
            elif many and any(not set(holes(x)) <= set(holes(many)) for x in forms[1:]): wrong.append(f"{lang}: too many places for numbers: {id}")
        wrong += [f"{lang}: nobody uses this: {id}" for id in have if id and id not in all]
    print("\n".join(wrong) or f"{len(all)} texts, all translated into {' and '.join(FORMS)}")
    return 1 if wrong else 0

if __name__ == "__main__": sys.exit(main())
