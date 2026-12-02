// extension.ts has two jobs: hand `.nf` files to `nf lsp` (diagnostics, completion, hover, go-to-definition, references,
// rename, formatting, signature help, outline, folding and semantic tokens), and register `nf dap` as a debug adapter.
//
// Syntax highlighting, comment tokens and bracket pairing do not go through this code: they are declared in package.json and
// language-configuration.json and are handled by VS Code itself.
//
// Which `nf` to use comes from the `nf.path` setting: the extension ships no compiler, so it uses whatever version is installed locally,
// avoiding two compilers disagreeing on screen. When the setting is empty, `nf` is looked up on PATH.
import * as fs from 'node:fs';
import * as vscode from 'vscode';
import { LanguageClient, TransportKind } from 'vscode-languageclient/node';
import type { ServerOptions } from 'vscode-languageclient/node';

let client: LanguageClient | undefined;

// nfWhere returns two things: the command used to start `nf`, and how to finish the sentence
// if it will not start. A path in the setting wins; a path that points at no file is the most
// common mistake, and what belongs on screen is where to fill it in, not the operating system's ENOENT.
//
function nfWhere(): { command: string; howTo: string } {
  const configured = vscode.workspace.getConfiguration('nf').get<string>('path')?.trim() ?? '';
  if (configured) {
    if (!fs.existsSync(configured)) {
      return {
        command: configured,
        howTo: `nf.path points to no file (${configured}). Set it to the full path of nf.exe on this machine; build the compiler with go build in compiler/.`,
      };
    }
    return { command: configured, howTo: 'Set nf.path to the local nf.exe.' };
  }
  return {
    command: 'nf',
    howTo: 'The extension ships no compiler: set nf.path to the full path of the local nf.exe, or add its directory to PATH.',
  };
}

// SETTINGS_ITEM is where the button on the error message lands: directly on nf.path.
//
const SETTINGS_ITEM = 'nf.path';

export function activate(context: vscode.ExtensionContext) {
  const { command, howTo } = nfWhere();
  const server: ServerOptions = {
    run: { command, args: ['lsp'], transport: TransportKind.stdio },
    debug: { command, args: ['lsp'], transport: TransportKind.stdio },
  };
  client = new LanguageClient('nf', 'nf language server', server, {
    documentSelector: [{ scheme: 'file', language: 'nf' }],
  });

  client.start().then(undefined, (err: unknown) => {
    void reportMissingCompiler(err, command, howTo);
  });

  context.subscriptions.push({
    dispose: () => {
      void client?.stop();
    },
  });

  // Debugging: VS Code speaks DAP itself; the extension only has to start `nf dap` as the adapter.
  context.subscriptions.push(
    vscode.debug.registerDebugAdapterDescriptorFactory('nf', {
      createDebugAdapterDescriptor() {
        const run = nfWhere();
        if (!fs.existsSync(run.command) && run.command !== 'nf') {
          void reportMissingCompiler(new Error('file not found'), run.command, run.howTo);
        }
        return new vscode.DebugAdapterExecutable(run.command, ['dap']);
      },
    }),
    // With no launch.json, F5 leaves program empty: fill it with the active editor's file.
    vscode.debug.registerDebugConfigurationProvider('nf', {
      resolveDebugConfiguration(_folder, config) {
        if (!config.program) {
          const editor = vscode.window.activeTextEditor;
          config.program = editor ? editor.document.fileName : '${file}';
        }
        return config;
      },
    }),
  );
}

// reportMissingCompiler says what failed together with where to fill the path in, and offers a
//
// button that lands on that very setting.
async function reportMissingCompiler(err: unknown, command: string, howTo: string) {
  const picked = await vscode.window.showErrorMessage(
    `Cannot start nf (${String(err)}). Using ${command}. ${howTo}`,
    'Open nf.path',
  );
  if (picked) {
    await vscode.commands.executeCommand('workbench.action.openSettings', SETTINGS_ITEM);
  }
}

export function deactivate(): Thenable<void> | undefined {
  return client?.stop();
}
