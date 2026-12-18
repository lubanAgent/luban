import {el, text, area, button, option, notice, field} from './controls.js';

const types={string:'文本',integer:'整数',number:'数字',boolean:'是 / 否'};

export function rowCompatible(schema, formFields=false) {
  if(!schema || typeof schema!=='object' || Array.isArray(schema))return false;
  if(!Object.keys(schema).length)return true;
  if(schema.type!=='object'||Object.keys(schema).some(k=>!['type','properties','required'].includes(k)))return false;
  const properties=schema.properties??{};
  if(typeof properties!=='object'||Array.isArray(properties))return false;
  const allowed=formFields?['type','format','description','title','examples']:['type','description'];
  return (!schema.required||Array.isArray(schema.required)&&schema.required.every(k=>Object.hasOwn(properties,k))) &&
    Object.values(properties).every(p=>{
      if(!p||Object.keys(p).some(k=>!allowed.includes(k)))return false;
      if(!formFields)return Object.hasOwn(types,p.type);
      if(p.type!=='string'||(p.format!==undefined&&p.format!=='binary'))return false;
      return p.examples===undefined || (p.format!=='binary' && Array.isArray(p.examples) &&
        p.examples.length===1 && typeof p.examples[0]==='string');
    });
}

// The raw editor retains contracts with nested types, constraints or references.
// Merely viewing a simple schema in the table also leaves its original JSON intact.
export function parameters(title, initial, {formFields=false}={}) {
  let original=initial ?? {}, rawMode=!rowCompatible(original,formFields), dirty=false;
  const scope=el('section',{class:'parameter-group'}), list=el('div',{class:'parameter-list'});
  const raw=area(JSON.stringify(original,null,2),5);
  raw.setAttribute('aria-label',title+' JSON');
  const error=notice(), content=el('div'), entries=[];
  const toggle=button('',switchMode,'text-action');
  function add(name='',spec={type:'string'},required=false){
    const key=text(name);
    key.placeholder='字段名';key.setAttribute('aria-label',title+'字段名');
    const description=formFields?null:el('input',{value:spec.description||'',placeholder:'例如：需要统计的文本','aria-label':title+'字段说明'});
    const choices=formFields?{string:'文本',file:'文件'}:types;
    const selected=formFields&&spec.format==='binary'?'file':spec.type;
    const type=el('select',{'aria-label':title+'字段类型'},...Object.entries(choices).map(([k,label])=>option(k,label,k===selected)));
    const check=formFields?null:el('input',{type:'checkbox',checked:required});
    const display=text(spec.title), example=text(spec.examples?.length?String(spec.examples[0]):'');
    display.placeholder='例如：会议记录';key.placeholder=formFields?'例如：notes':'例如：text';
    const entry={key,description,storedDescription:spec.description,type,check,display,example};
    const remove=button('移除',()=>{entries.splice(entries.indexOf(entry),1);row.remove();dirty=true;scope.dispatchEvent(new Event('change',{bubbles:true}));});
    const exampleField=field('示例值',example);
    exampleField.hidden=type.value==='file';
    type.onchange=()=>{exampleField.hidden=type.value==='file';dirty=true;};
    const row=formFields?el('div',{class:'form-field-card'},
      el('div',{class:'field-grid'},field('显示名称',display),field('字段名',key),field('类型',type),exampleField),remove)
      :el('div',{class:'parameter-row'},key,type,description,el('label',{},check,'必填'),remove);
    row.oninput=()=>{dirty=true;};entries.push(entry);list.append(row);return key;
  }
  function populate(){
    entries.length=0;list.replaceChildren();
    for(const [name,p] of Object.entries(original.properties||{}))add(name,p,(original.required||[]).includes(name));
    dirty=false;
  }
  function read(){
    if(rawMode){
      try{const value=JSON.parse(raw.value);if(!value||Array.isArray(value)||typeof value!=='object')throw Error();return value;}
      catch{throw Error(title+'需要有效的 JSON Schema 对象');}
    }
    if(formFields&&!entries.length)throw Error('请在输入表单中添加至少一个字段');
    if(!dirty)return formFields?{...original,required:Object.keys(original.properties)}:original;
    const properties=Object.create(null),required=[];
    for(const e of entries){
      const key=e.key.value.trim();if(!key)throw Error(title+'有空的字段名');
      if(Object.hasOwn(properties,key))throw Error(title+'有重复字段：'+key);
      const isFile=formFields && e.type.value==='file';
      properties[key]=isFile?{type:'string',format:'binary'}:{type:e.type.value};
      if(formFields && e.display.value.trim())properties[key].title=e.display.value.trim();
      if(formFields && !isFile && e.example.value!=='')properties[key].examples=[e.example.value];
      const description=e.description?.value.trim()??e.storedDescription;
      if(description)properties[key].description=description;
      if(formFields||e.check.checked)required.push(key);
    }
    return {type:'object',properties,...(required.length?{required}:{})};
  }
  function switchMode(){
    try{
      const value=read();
      if(rawMode && !rowCompatible(value,formFields))throw Error('包含嵌套类型或约束，请继续使用 JSON 编辑。');
      original=value;raw.value=JSON.stringify(value,null,2);rawMode=!rawMode;
      if(!rawMode)populate();error.textContent='';paint();
    }catch(e){error.textContent=e.message;}
  }
  const append=button('添加字段',()=>{add().focus();dirty=true;scope.dispatchEvent(new Event('change',{bubbles:true}));});
  function paint(){
    toggle.textContent=rawMode?'字段表单':'编辑 JSON';
    content.replaceChildren(...(rawMode?[raw]:[list,append]));
  }
  if(!rawMode)populate();
  scope.append(el('header',{},el('h3',{},title),formFields?null:toggle),content,error);paint();
  return {node:scope,read};
}
