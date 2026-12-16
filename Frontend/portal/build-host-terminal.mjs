import {build} from 'esbuild';
await build({entryPoints:['src/host-terminal.js'],outfile:'../../Controller/internal/hypervpanel/terminal.mjs',loader:{'.css':'text'},bundle:true,minify:true,format:'esm',target:'es2022'});
