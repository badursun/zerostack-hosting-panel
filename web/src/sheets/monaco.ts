// A slim Monaco: the editor core with the features an HTML/CSS/JS editor needs (find and
// replace, folding, brackets, comments, multi-cursor, line operations, suggestions) and the
// languages of static sites. The TypeScript language service (~7 MB worker) is left out:
// JavaScript gets syntax highlighting only.
import 'monaco-esm/vs/editor/browser/coreCommands.js'
import 'monaco-esm/vs/editor/browser/widget/codeEditor/codeEditorWidget.js'
import 'monaco-esm/vs/base/browser/ui/codicons/codicon/codicon.css'
import 'monaco-esm/vs/base/browser/ui/codicons/codicon/codicon-modifiers.css'
import 'monaco-esm/vs/editor/contrib/bracketMatching/browser/bracketMatching.js'
import 'monaco-esm/vs/editor/contrib/clipboard/browser/clipboard.js'
import 'monaco-esm/vs/editor/contrib/comment/browser/comment.js'
import 'monaco-esm/vs/editor/contrib/contextmenu/browser/contextmenu.js'
import 'monaco-esm/vs/editor/contrib/cursorUndo/browser/cursorUndo.js'
import 'monaco-esm/vs/features/find/register.js'
import 'monaco-esm/vs/editor/contrib/find/browser/findController.js'
import 'monaco-esm/vs/editor/contrib/folding/browser/folding.js'
import 'monaco-esm/vs/editor/contrib/hover/browser/hoverContribution.js'
import 'monaco-esm/vs/editor/contrib/indentation/browser/indentation.js'
import 'monaco-esm/vs/editor/contrib/linesOperations/browser/linesOperations.js'
import 'monaco-esm/vs/editor/contrib/linkedEditing/browser/linkedEditing.js'
import 'monaco-esm/vs/editor/contrib/multicursor/browser/multicursor.js'
import 'monaco-esm/vs/editor/contrib/suggest/browser/suggestController.js'
import 'monaco-esm/vs/editor/contrib/wordHighlighter/browser/wordHighlighter.js'
import 'monaco-esm/vs/editor/contrib/wordOperations/browser/wordOperations.js'
import 'monaco-esm/vs/editor/standalone/browser/iPadShowKeyboard/iPadShowKeyboard.js'
import 'monaco-esm/vs/editor/standalone/browser/quickAccess/standaloneGotoLineQuickAccess.js'
import 'monaco-esm/vs/editor/common/standaloneStrings.js'
import 'monaco-esm/vs/languages/definitions/html/register.js'
import 'monaco-esm/vs/languages/definitions/css/register.js'
import 'monaco-esm/vs/languages/definitions/javascript/register.js'
import 'monaco-esm/vs/languages/definitions/typescript/register.js'
import 'monaco-esm/vs/languages/definitions/xml/register.js'
import 'monaco-esm/vs/languages/definitions/markdown/register.js'
import 'monaco-esm/vs/languages/features/css/register.js'
import 'monaco-esm/vs/languages/features/html/register.js'
import 'monaco-esm/vs/languages/features/json/register.js'

import * as api from 'monaco-esm/vs/editor/editor.api.js'
import type * as Monaco from 'monaco-editor'

/** The editor API, typed with monaco-editor's public declarations. */
export const monaco = api as typeof Monaco
