import {el,button} from './controls.js';
import {parameters,rowCompatible} from './parameters.js';

function legacyDefinition(schema) {
  return el('details',{class:'disclosure'},el('summary',{},'查看已有输入定义'),
    el('pre',{class:'pre'},JSON.stringify(schema,null,2)));
}

export function inputDescription(schema) {
  if(schema?.type==='string' && Object.keys(schema).length===1)return el('p',{},'文本');
  if(!rowCompatible(schema,true))return legacyDefinition(schema);
  const list=el('div',{class:'input-definitions'});
  for(const [key,spec] of Object.entries(schema.properties||{})){
    const type=spec.format==='binary'?'文件':'文本';
    const name=spec.title || key;
    list.append(el('div',{class:'doc-row'},el('div',{},el('strong',{},name),
      spec.title && spec.title!==key?el('small',{},key):null,
      spec.description?el('small',{},spec.description):null,
      spec.examples?.length?el('small',{},'示例：'+spec.examples[0]):null),
      el('span',{},type+(schema.required?.includes(key)?'':' · 可选'))));
  }
  if(!list.childElementCount)list.append(el('p',{class:'muted'},'尚未配置输入字段'));
  return list;
}

function formInput(initialSchema) {
  const initial=initialSchema??{type:'object'};
  if(rowCompatible(initial,true))return parameters('输入字段',initial,{formFields:true});

  // Older revisions can contain numeric or nested schemas. Keep their contract
  // intact unless the author explicitly replaces it in a new revision.
  const node=el('section',{class:'agent-io'});
  const replacement=parameters('输入字段',{type:'object'},{formFields:true});
  let replacing=false;
  function paint(){
    if(replacing){
      node.replaceChildren(replacement.node,button('沿用原定义',()=>{replacing=false;paint();}));
    }else{
      node.replaceChildren(el('h3',{},'输入 Schema'),legacyDefinition(initial),
        button('重新定义文本或文件字段',()=>{replacing=true;paint();}));
    }
  }
  paint();
  return {node,read:()=>replacing?replacement.read():initial};
}

// Keep the form draft when switching to plain text or editing the node list.
export function agentInput(initial){
  const isText=!initial||initial.type==='string';
  const form=formInput(isText?null:initial);
  const content=el('div');
  const plain=button('单段文本',()=>select(true));
  const fields=button('多字段表单',()=>select(false));
  const controls=el('div',{class:'input-options',role:'group','aria-label':'输入格式'},plain,fields);
  const node=el('section',{class:'agent-editor-card agent-input-card'},
    el('div',{class:'input-heading'},el('h2',{},'任务输入'),controls),content);
  let text;
  function select(value){
    if(text!==undefined&&value!==text)node.dispatchEvent(new Event('change',{bubbles:true}));
    text=value;
    plain.setAttribute('aria-pressed',String(text));
    fields.setAttribute('aria-pressed',String(!text));
    content.replaceChildren(text?el('small',{class:'muted'},'试跑时输入一段文字。'):form.node);
  }
  select(isText);
  return {node,read:()=>text?(isText&&initial?initial:{type:'string'}):form.read()};
}
