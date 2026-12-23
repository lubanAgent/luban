// Read small stored/deflated entries directly in memory. Never interpret OS paths.
const limit=1024*1024;
const utf8=new TextDecoder('utf-8',{fatal:true});
const invalid=()=>{throw Error('请使用标准 UTF-8 ZIP，包含一个 SKILL.md 和最多 64 份附件。');};

const crcTable=Uint32Array.from({length:256},(_,value)=>{
  for(let i=0;i<8;i++)value=(value>>>1)^((value&1)?0xedb88320:0);
  return value;
});
async function verify(blob,expected){
  let crc=-1;
  for(const byte of new Uint8Array(await blob.arrayBuffer()))crc=(crc>>>8)^crcTable[(crc^byte)&255];
  if((~crc>>>0)!==expected)throw Error('ZIP 文件校验失败，请重新打包。');
  return blob;
}

async function inflate(blob,size){
  const reader=blob.stream().pipeThrough(new DecompressionStream('deflate-raw')).getReader();
  const chunks=[];
  let total=0;
  try{
    for(;;){
      const {done,value}=await reader.read();
      if(done)break;
      if((total+=value.length)>size)invalid();
      chunks.push(value);
    }
    if(total!==size)invalid();
    return new Blob(chunks);
  }finally{await reader.cancel();}
}

export async function readSkillZip(file){
  if(file.size>66*limit)throw Error('ZIP 文件超过 66 MiB');
  const bytes=await file.arrayBuffer(),view=new DataView(bytes);
  const word=i=>view.getUint16(i,true),dword=i=>view.getUint32(i,true);
  let end=file.size-22;
  for(;end>=Math.max(0,file.size-65557)&&dword(end)!==0x06054b50;--end){}
  if(end<0||dword(end)!==0x06054b50||word(end+10)>512||word(end+4)||word(end+6)||
     end+22+word(end+20)!==file.size||dword(end+16)+dword(end+12)!==end)invalid();
  const entries=[];
  let pos=dword(end+16);
  for(let i=0;i<word(end+10);++i){
    if(dword(pos)!==0x02014b50||(word(pos+8)&1))invalid();
    const method=word(pos+10),crc=dword(pos+16),length=dword(pos+20),size=dword(pos+24),offset=dword(pos+42);
    const name=utf8.decode(new Uint8Array(bytes,pos+46,word(pos+28)));
    pos+=46+word(pos+28)+word(pos+30)+word(pos+32);
    if(name.endsWith('/')||name.startsWith('__MACOSX/')||name.endsWith('.DS_Store'))continue;
    if(size>limit||entries.length>=65||dword(offset)!==0x04034b50||![0,8].includes(method))invalid();
    const begin=offset+30+word(offset+26)+word(offset+28);
    if(begin+length>dword(end+16)||(method===0&&size!==length)||word(offset+8)!==method||
       name!==utf8.decode(new Uint8Array(bytes,offset+30,word(offset+26))))invalid();
    const blob=file.slice(begin,begin+length);
    entries.push({name,blob:await verify(method===8?await inflate(blob,size):blob,crc)});
  }
  const roots=entries.filter(e=>e.name.split('/').at(-1)==='SKILL.md');
  if(roots.length!==1)invalid();
  const root=roots[0],prefix=root.name.slice(0,-8);
  const names=new Set();
  for(const entry of entries){
    if(!entry.name.startsWith(prefix)||/[\\:\u0000-\u001f\u007f]/u.test(entry.name)||
       entry.name.split('/').some(p=>!p||p==='.'||p==='..'))invalid();
    entry.path=entry.name.slice(prefix.length);
    if(new TextEncoder().encode(entry.path).length>255||names.has(entry.path))invalid();
    names.add(entry.path);
  }
  for(const path of names)if([...names].some(other=>other.startsWith(path+'/')))invalid();
  return {markdown:utf8.decode(await root.blob.arrayBuffer()),entries:entries.filter(e=>e!==root)};
}
