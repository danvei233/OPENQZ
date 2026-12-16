import {build} from 'esbuild';
import {writeFile} from 'node:fs/promises';
import {fileURLToPath} from 'node:url';
import path from 'node:path';
const base=fileURLToPath(new URL('../argus-vendor/',import.meta.url)),source=path.join(base,'website/src');
const result=await build({entryPoints:[path.join(base,'plugin.tsx')],bundle:true,minify:true,write:false,outdir:'out',format:'esm',target:'es2022',jsx:'automatic',alias:{'@':source},loader:{'.svg':'dataurl'},define:{'process.env.NODE_ENV':'"production"'}});
const css=result.outputFiles.find(o=>o.path.endsWith('.css')).text,js=result.outputFiles.find(o=>o.path.endsWith('.js')).text;
await writeFile(new URL('../../Controller/internal/hypervpanel/argus.mjs',import.meta.url),'/*! Argus | Ray-lea/Argus | AGPL-3.0 | adapted for OpenQZ */\nconst sheet=document.createElement("style");sheet.textContent='+JSON.stringify(css)+';document.head.append(sheet);\n'+js);
