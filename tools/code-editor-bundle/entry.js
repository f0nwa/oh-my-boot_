import {
  EditorView,
  keymap,
  lineNumbers,
  highlightActiveLine,
  highlightActiveLineGutter,
  drawSelection,
  dropCursor,
  rectangularSelection,
  crosshairCursor
} from '@codemirror/view';
import { EditorState, Compartment } from '@codemirror/state';
import {
  defaultKeymap,
  history,
  historyKeymap,
  indentWithTab
} from '@codemirror/commands';
import {
  indentOnInput,
  indentUnit,
  bracketMatching,
  foldGutter,
  foldKeymap,
  syntaxHighlighting,
  HighlightStyle,
  StreamLanguage
} from '@codemirror/language';
import {
  search,
  searchKeymap,
  highlightSelectionMatches,
  openSearchPanel,
  closeSearchPanel
} from '@codemirror/search';
import { xml } from '@codemirror/lang-xml';
import { json } from '@codemirror/lang-json';
import { powerShell } from '@codemirror/legacy-modes/mode/powershell';
import { shell } from '@codemirror/legacy-modes/mode/shell';
import { vbScript } from '@codemirror/legacy-modes/mode/vbscript';
import { tags as t } from '@lezer/highlight';

// Lightweight StreamLanguage for Windows Registry (.reg) files.
const regMode = StreamLanguage.define({
  startState() {
    return { afterEq: false };
  },
  token(stream, state) {
    if (stream.sol()) {
      state.afterEq = false;
      if (stream.match(/^Windows Registry Editor Version\s+\d+\.\d+/i)) return 'keyword';
      if (stream.match(/^REGEDIT4\b/i)) return 'keyword';
    }
    if (stream.eatSpace()) return null;
    if (stream.sol() && stream.peek() === ';') {
      stream.skipToEnd();
      return 'comment';
    }
    if (stream.peek() === ';') {
      stream.skipToEnd();
      return 'comment';
    }
    if (stream.sol() && stream.peek() === '[') {
      stream.skipToEnd();
      return 'heading';
    }
    if (!state.afterEq) {
      if (stream.peek() === '"') {
        stream.next();
        while (!stream.eol()) {
          const ch = stream.next();
          if (ch === '\\') { stream.next(); continue; }
          if (ch === '"') break;
        }
        return 'propertyName';
      }
      if (stream.eat('@')) return 'propertyName';
      if (stream.eat('=')) {
        state.afterEq = true;
        return 'operator';
      }
    } else {
      if (stream.match(/^(?:dword|qword|hex(?:\([0-9a-fA-F]+\))?):/i)) return 'keyword';
      if (stream.peek() === '"') {
        stream.next();
        while (!stream.eol()) {
          const ch = stream.next();
          if (ch === '\\') { stream.next(); continue; }
          if (ch === '"') break;
        }
        return 'string';
      }
      if (stream.match(/^[0-9a-fA-F]+/)) return 'number';
      if (stream.eat('-') && stream.eol()) return 'keyword';
    }
    stream.next();
    return null;
  }
});

// Lightweight StreamLanguage for Windows Batch (.cmd / .bat).
const cmdKeywords = /^(?:echo|off|on|set|setlocal|endlocal|if|else|for|in|do|goto|call|exit|not|exist|defined|equ|neq|lss|leq|gtr|geq|errorlevel|cd|chdir|md|mkdir|rd|rmdir|del|erase|copy|xcopy|robocopy|move|ren|rename|type|start|timeout|ping|reg|net|sc|wmic|powershell|pwsh|bcdedit|diskpart|dism|pnputil|schtasks|icacls|takeown|attrib|pushd|popd|shift|cls|pause|title|color|chcp)\b/i;

const cmdMode = StreamLanguage.define({
  token(stream) {
    if (stream.eatSpace()) return null;
    if (stream.sol()) {
      if (stream.match(/^::.*/)) return 'comment';
      if (stream.match(/^@?rem\b.*/i)) return 'comment';
      if (stream.match(/^:[A-Za-z0-9_.-]+/)) return 'heading';
    }
    if (stream.match(/^%[A-Za-z0-9_~.*-]+%?/)) return 'variableName';
    if (stream.match(/^![A-Za-z0-9_~.-]+!/)) return 'variableName';
    if (stream.peek() === '"') {
      stream.next();
      while (!stream.eol()) {
        if (stream.next() === '"') break;
      }
      return 'string';
    }
    if (stream.match(cmdKeywords)) return 'keyword';
    if (stream.match(/^\/[A-Za-z0-9:?_-]+/)) return 'propertyName';
    if (stream.match(/^\d+\b/)) return 'number';
    stream.next();
    return null;
  }
});

// Lightweight StreamLanguage for Windows diskpart scripts.
const diskpartKeywords = /^(?:select|disk|partition|volume|vdisk|clean|convert|gpt|mbr|create|primary|efi|msr|extended|logical|format|quick|fs|label|assign|letter|active|shrink|extend|delete|override|online|offline|attributes|set|id|detail|list|rescan|exit)\b/i;

const diskpartMode = StreamLanguage.define({
  token(stream) {
    if (stream.eatSpace()) return null;
    if (stream.sol() && stream.match(/^rem\b.*/i)) return 'comment';
    if (stream.peek() === '"') {
      stream.next();
      while (!stream.eol()) {
        if (stream.next() === '"') break;
      }
      return 'string';
    }
    if (stream.match(diskpartKeywords)) return 'keyword';
    if (stream.match(/^[A-Za-z]+(?==)/)) return 'propertyName';
    if (stream.match(/^\d+\b/)) return 'number';
    stream.next();
    return null;
  }
});

const psLang = StreamLanguage.define(powerShell);
const shLang = StreamLanguage.define(shell);
const vbsLang = StreamLanguage.define(vbScript);

function languageFor(lang) {
  switch ((lang || '').toLowerCase()) {
    case 'ps1':
    case 'powershell':
      return psLang;
    case 'reg':
      return regMode;
    case 'cmd':
    case 'bat':
      return cmdMode;
    case 'vbs':
    case 'vbscript':
      return vbsLang;
    case 'diskpart':
      return diskpartMode;
    case 'sh':
    case 'bash':
    case 'shell':
      return shLang;
    case 'xml':
      return xml();
    case 'json':
      return json();
    default:
      return [];
  }
}

const pultHighlight = HighlightStyle.define([
  { tag: [t.comment, t.lineComment, t.blockComment], color: 'var(--syn-comment)', fontStyle: 'italic' },
  { tag: [t.keyword, t.controlKeyword, t.operatorKeyword, t.definitionKeyword, t.moduleKeyword, t.modifier], color: 'var(--syn-keyword)', fontWeight: '500' },
  { tag: [t.heading, t.labelName, t.tagName], color: 'var(--syn-section)', fontWeight: '600' },
  { tag: [t.string, t.special(t.string), t.attributeValue], color: 'var(--syn-string)' },
  { tag: [t.number, t.integer, t.float, t.bool, t.atom], color: 'var(--syn-number)' },
  { tag: [t.variableName, t.special(t.variableName)], color: 'var(--syn-var)' },
  { tag: [t.propertyName, t.attributeName, t.function(t.variableName)], color: 'var(--syn-key)' },
  { tag: [t.operator, t.punctuation], color: 'var(--text-2)' }
]);

const pultTheme = EditorView.theme({
  '&': {
    height: '100%',
    backgroundColor: 'var(--bg)',
    color: 'var(--text)',
    fontFamily: 'var(--mono)',
    fontSize: '13px'
  },
  '.cm-scroller': {
    fontFamily: 'var(--mono)',
    lineHeight: '1.6',
    overflow: 'auto'
  },
  '.cm-content': {
    padding: '12px 0',
    caretColor: 'var(--accent)'
  },
  '.cm-line': {
    padding: '0 16px'
  },
  '&.cm-focused .cm-cursor': {
    borderLeftColor: 'var(--accent)',
    borderLeftWidth: '2px'
  },
  '&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground': {
    backgroundColor: 'rgba(242, 169, 59, 0.22)'
  },
  '.cm-activeLine': {
    backgroundColor: 'var(--syn-active-line)'
  },
  '.cm-gutters': {
    backgroundColor: 'var(--panel)',
    color: 'var(--faint)',
    borderRight: '1px solid var(--line)',
    userSelect: 'none'
  },
  '.cm-activeLineGutter': {
    backgroundColor: 'var(--chip)',
    color: 'var(--text)'
  },
  '.cm-foldGutter .cm-gutterElement': {
    padding: '0 4px',
    cursor: 'pointer'
  },
  '.cm-lineNumbers .cm-gutterElement': {
    padding: '0 8px 0 12px',
    minWidth: '38px',
    fontVariantNumeric: 'tabular-nums'
  },
  '.cm-matchingBracket, .cm-nonmatchingBracket': {
    backgroundColor: 'rgba(242, 169, 59, 0.25)',
    outline: '1px solid var(--accent)'
  },
  '.cm-selectionMatch': {
    backgroundColor: 'rgba(242, 169, 59, 0.16)'
  },
  '.cm-searchMatch': {
    backgroundColor: 'rgba(242, 169, 59, 0.28)',
    outline: '1px solid rgba(242, 169, 59, 0.6)'
  },
  '.cm-searchMatch.cm-searchMatch-selected': {
    backgroundColor: 'rgba(242, 169, 59, 0.48)'
  },
  '.cm-panels': {
    backgroundColor: 'var(--panel)',
    color: 'var(--text)',
    borderBottom: '1px solid var(--line)'
  },
  '.cm-panels.cm-panels-top': {
    borderBottom: '1px solid var(--line)'
  },
  '.cm-search': {
    padding: '8px 14px',
    fontFamily: 'var(--sans)',
    fontSize: '12px',
    display: 'flex',
    flexWrap: 'wrap',
    alignItems: 'center',
    gap: '6px'
  },
  '.cm-search input, .cm-search button': {
    fontFamily: 'var(--sans)',
    fontSize: '12px'
  },
  '.cm-search input[type="text"], .cm-search .cm-textfield': {
    backgroundColor: 'var(--bg)',
    color: 'var(--text)',
    border: '1px solid var(--line-strong)',
    borderRadius: '6px',
    padding: '4px 8px',
    minHeight: '28px',
    margin: '0'
  },
  '.cm-search button.cm-button': {
    backgroundImage: 'none',
    backgroundColor: 'var(--panel)',
    color: 'var(--text)',
    border: '1px solid var(--line-strong)',
    borderRadius: '6px',
    padding: '4px 10px',
    minHeight: '28px',
    margin: '0',
    cursor: 'pointer'
  },
  '.cm-search button.cm-button:hover': {
    backgroundColor: 'var(--chip)'
  },
  '.cm-search label': {
    display: 'inline-flex',
    alignItems: 'center',
    gap: '4px',
    color: 'var(--text-2)',
    fontSize: '12px',
    margin: '0 4px'
  },
  '.cm-search button[name="close"]': {
    color: 'var(--muted)',
    backgroundColor: 'transparent',
    border: '0',
    fontSize: '16px',
    padding: '2px 6px',
    cursor: 'pointer'
  },
  '&.cm-focused': {
    outline: 'none'
  }
});

const textEncoder = typeof TextEncoder !== 'undefined' ? new TextEncoder() : null;
function byteLength(str) {
  if (textEncoder) return textEncoder.encode(str).length;
  return str.length;
}

export function createEditor(opts) {
  const langComp = new Compartment();
  const wrapComp = new Compartment();
  const readOnlyComp = new Compartment();

  function cursorInfo(state) {
    const sel = state.selection.main;
    const lineObj = state.doc.lineAt(sel.head);
    const text = state.doc.toString();
    return {
      line: lineObj.number,
      col: sel.head - lineObj.from + 1,
      lines: state.doc.lines,
      bytes: byteLength(text),
      selected: Math.abs(sel.to - sel.from)
    };
  }

  function buildExtensions(lang, wrap, readOnly) {
    const customKeys = [];
    if (opts.onApply) {
      customKeys.push({
        key: 'Mod-Enter',
        run() {
          opts.onApply();
          return true;
        }
      });
    }
    const exts = [
      lineNumbers(),
      highlightActiveLineGutter(),
      foldGutter(),
      history(),
      drawSelection(),
      dropCursor(),
      indentOnInput(),
      indentUnit.of('    '),
      bracketMatching(),
      rectangularSelection(),
      crosshairCursor(),
      highlightActiveLine(),
      highlightSelectionMatches(),
      search({ top: true }),
      syntaxHighlighting(pultHighlight),
      pultTheme,
      keymap.of([
        ...customKeys,
        ...defaultKeymap,
        ...searchKeymap,
        ...historyKeymap,
        ...foldKeymap,
        indentWithTab
      ]),
      langComp.of(languageFor(lang)),
      wrapComp.of(wrap ? EditorView.lineWrapping : []),
      readOnlyComp.of([
        EditorState.readOnly.of(!!readOnly),
        EditorView.editable.of(!readOnly)
      ]),
      EditorView.updateListener.of((update) => {
        if (update.docChanged && opts.onChange) {
          opts.onChange(update.state.doc.toString(), update.view);
        }
        if ((update.docChanged || update.selectionSet) && opts.onCursor) {
          opts.onCursor(cursorInfo(update.state));
        }
      })
    ];
    if (opts.phrases && typeof opts.phrases === 'object') {
      exts.push(EditorState.phrases.of(opts.phrases));
    }
    return exts;
  }

  function createState(doc, lang, wrap, readOnly) {
    return EditorState.create({
      doc: doc || '',
      extensions: buildExtensions(lang, wrap, readOnly)
    });
  }

  const view = new EditorView({
    state: createState(opts.doc, opts.lang, opts.wrap, opts.readOnly),
    parent: opts.parent
  });

  if (opts.onCursor) {
    opts.onCursor(cursorInfo(view.state));
  }

  return {
    view,
    createState,
    getState() { return view.state; },
    setState(st) {
      view.setState(st);
      if (opts.onCursor) opts.onCursor(cursorInfo(view.state));
    },
    getDoc() { return view.state.doc.toString(); },
    setDoc(text) {
      view.dispatch({
        changes: { from: 0, to: view.state.doc.length, insert: text || '' }
      });
    },
    setLang(lang) {
      view.dispatch({ effects: langComp.reconfigure(languageFor(lang)) });
    },
    setWrap(wrap) {
      view.dispatch({ effects: wrapComp.reconfigure(wrap ? EditorView.lineWrapping : []) });
    },
    openSearch() {
      openSearchPanel(view);
    },
    closeSearch() {
      closeSearchPanel(view);
    },
    focus() { view.focus(); },
    destroy() { view.destroy(); }
  };
}
