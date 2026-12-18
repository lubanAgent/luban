import {area, button, catalogTable, el, field, link, notice, text} from './controls.js';
import {deleteCell} from './delete-dialog.js';

const date=new Intl.DateTimeFormat('zh-CN',{year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit'});
export const capabilityTitle='能力库';
const status=enabled=>el('span',{class:'catalog-status'+(enabled?' active':'')},enabled?'已启用':'已停用');
const cell=value=>el('td',{},value);
export const toolSource=kind=>({go:'Go Tool',system:'系统工具'})[kind]??kind;
export const functionSource=item=>item.function_key;

function nameCell(item,kind,label,description) {
  return el('td',{class:'catalog-name'},link(label,kind+'/'+item.id,'catalog-title'),
    description?el('small',{class:'catalog-description'},description):null);
}

const views={
  tools:{
    label:'Tool',button:'新建 Tool',headings:['名称 / 用途','来源','维护人','操作类型','引用的 Agent','启用状态','登记时间','操作'],
    search:item=>[item.name,item.description,item.key,item.kind],
    row:item=>el('tr',{},nameCell(item,'tools',item.name,item.description),
      cell(toolSource(item.kind)),cell(item.owner),cell(item.access_mode==='write'?'写入':'只读'),
      cell(link(item.agent_count+' 个','tools/'+item.id+'?view=references')),cell(status(item.enabled)),
      cell(date.format(new Date(item.created_at))))
  },
  functions:{
    label:'Workflow 函数',button:'登记函数',headings:['名称 / 用途','函数标识','维护人','启用状态','登记时间','操作'],
    search:item=>[item.name,item.description,item.function_key],
    row:item=>el('tr',{},nameCell(item,'functions',item.name,item.description),cell(item.function_key),cell(item.owner),cell(status(item.enabled)),cell(date.format(new Date(item.created_at))))
  },
  'mcp-connections':{
    label:'MCP 连接',button:'新增 MCP 连接',headings:['连接名称 / 地址','维护人','启用状态','登记时间','操作'],
    search:item=>[item.connection_key,item.endpoint],
    row:item=>el('tr',{},nameCell(item,'mcp-connections',item.connection_key,item.endpoint),
      cell(item.owner),cell(status(item.enabled)),cell(date.format(new Date(item.created_at))))
  }
};

export function capabilityTabs(kind,admin) {
  const tabs=el('nav',{class:'agent-detail-nav capability-tabs','aria-label':capabilityTitle});
  for(const [path,label] of [['skills','Skills'],...Object.entries(views).map(([key,entry])=>[key,entry.label])]){
    if(path==='mcp-connections'&&!admin)continue;
    tabs.append(el('a',{href:'#/'+path,'aria-current':path===kind?'page':undefined},label));
  }
  return tabs;
}

export function capabilityListing(kind,items,admin,go,api) {
  const view=views[kind];
  const search=el('input',{type:'search',placeholder:'搜索'+view.label,'aria-label':'搜索'+view.label});
  const body=el('tbody');
  async function remove(item){
    await api('/'+kind+'/'+item.id,'DELETE');
    items=items.filter(row=>row.id!==item.id);
    paint();
  }
  function paint(){
    const query=search.value.trim().toLowerCase();
    const matches=items.filter(item=>view.search(item).join(' ').toLowerCase().includes(query));
    body.replaceChildren(...matches.map(item=>{
      const row=view.row(item);
      const blocked=item.kind==='system'?'该 Tool 随平台初始化，可在详情页停用':'';
      row.append(deleteCell(item.name||item.connection_key,()=>remove(item),blocked));
      return row;
    }));
    if(!matches.length)body.append(el('tr',{},el('td',{colspan:view.headings.length,class:'empty'},query?'无匹配记录':'暂无'+view.label)));
  }
  search.oninput=paint;
  paint();
  return el('section',{class:'workspace catalog-workspace capability-catalog'},
    el('div',{class:'toolbar'},el('h1',{},capabilityTitle),button(view.button,()=>go(kind+'/new'),'primary')),
    capabilityTabs(kind,admin),el('div',{class:'search'},search),catalogTable(view.label+' 列表',view.headings,body));
}

export function functionFields(initial={},locked=false) {
  const key=text(initial.function_key,true),name=text(initial.name,true);
  key.placeholder='例如：normalize_text';
  key.readOnly=locked;
  name.placeholder='例如：整理输入文本';
  name.maxLength=160;
  key.maxLength=96;
  return {
    node:el('div',{class:'basic-fields'},field('显示名称',name),field('函数标识',key)),
    read(){
      const displayName=name.value.trim(), functionKey=key.value.trim();
      if(!displayName){name.focus();throw Error('请填写显示名称');}
      if(!functionKey){key.focus();throw Error('请填写函数标识');}
      return {function_key:functionKey,name:displayName,
        description:initial.description,impl_ref:initial.impl_ref,signature:initial.signature};
    }
  };
}

function connectionFields(item,api) {
  const alias=text(item.connection_key,true);
  alias.readOnly=!!item.id;
  alias.placeholder='例如：example_search';
  const savedJSON=item.config_json?JSON.stringify({[item.connection_key]:item.config_json},null,2):'';
  const json=area(savedJSON,8);
  json.classList.add('mcp-json');
  json.required=!item.id;
  json.spellcheck=false;
  json.placeholder=`{
  "example_search": {
    "url": "https://mcp.example.com/mcp",
    "type": "http",
    "headers": { "Cookie": "${'${COOKIE_VALUE}'}" }
  }
}`;
  const feedback=el('p',{class:'notice','aria-live':'polite'});
  const details=el('div',{class:'mcp-import-details'});
  const selection=el('select',{'aria-label':'选择要导入的 MCP 连接'});
  const selector=field('选择要导入的 MCP 连接',selection);
  selector.hidden=true;
  const fields=el('div',{class:'mcp-variable-fields'});
  const variables=new Map();
  let parsed=item, parsedText=savedJSON,pending=false, generation=0,timer,importedAlias='';
  function showVariables(list) {
    const previous=new Map(variables);
    variables.clear();
    fields.replaceChildren();
    for(const variable of list||[]){
      const input=previous.get(variable.name)||el('input',{type:'password',autocomplete:'new-password',maxlength:8192});
      input.placeholder=variable.configured?'已配置，留空沿用原值':'填写变量值';
      variables.set(variable.name,input);
      fields.append(field(variable.name,input));
    }
    fields.hidden=variables.size===0;
  }
  function paintInfo(value){
    details.textContent=value.endpoint?`服务地址 ${value.endpoint} · Streamable HTTP`:'';
    feedback.textContent=value.connection_issue||'';
    const entries=value.connections||[];
    selector.hidden=entries.length<2;
    selection.replaceChildren(el('option',{value:''},'请选择'),
      ...entries.map(name=>el('option',{value:name},name)));
    selection.value=value.config_name||'';
    showVariables(value.variables);
  }
  paintInfo(item);
  function preview(selected=''){
    clearTimeout(timer);
    const revision=++generation,raw=json.value.trim();
    parsedText='';
    pending=!!raw;
    feedback.textContent='';
    if(!raw||raw===savedJSON){
      parsed=item;
      parsedText=raw;
      pending=false;
      paintInfo(item);
      return;
    }
    timer=setTimeout(async()=>{
      try{
        const reply=await api('/mcp-connections/import-preview','POST',{config_json:raw,config_name:selected});
        if(revision!==generation)return;
        if(parsed.endpoint!==reply.endpoint)variables.clear();
        parsed=reply;
        parsedText=raw;
        if(!item.id&&(!alias.value.trim()||alias.value===importedAlias)&&reply.connection_key){
          importedAlias=reply.connection_key;
          alias.value=importedAlias;
        }
        if(item.endpoint===reply.endpoint){
          const saved=new Map((item.variables||[]).map(v=>[v.name,v.configured]));
          reply.variables=(reply.variables||[]).map(v=>({...v,configured:!!saved.get(v.name)}));
        }
        paintInfo(reply);
      }catch(err){
        if(revision!==generation)return;
        details.textContent='';
        selector.hidden=true;
        showVariables([]);
        feedback.textContent=err.message;
      }finally{
        if(revision===generation)pending=false;
      }
    },220);
  }
  json.oninput=()=>preview();
  selection.onchange=()=>preview(selection.value);
  return {
    node:el('div',{},field('连接名称',alias),field('MCP 配置 JSON',json),feedback,selector,
      details,fields),
    read(){
      if(pending)throw Error('正在解析 MCP 配置，请稍候');
      const raw=json.value.trim();
      if(raw!==parsedText){json.focus();throw Error('请填写有效的 MCP 配置 JSON');}
      if(parsed.connection_issue)throw Error(parsed.connection_issue);
      return {connection_key:alias.value.trim(),
        endpoint:parsed.endpoint,config_json:raw!==savedJSON?(raw||undefined):undefined,config_name:parsed.config_name||undefined,
        variables:Object.fromEntries([...variables].filter(([,input])=>input.value!=='').map(([key,input])=>[key,input.value]))};
    }
  };
}

export function capabilityEditor(kind,item,save,api) {
  const isFunction=kind==='functions';
  const fields=isFunction?functionFields(item??{},!!item):connectionFields(item??{},api);
  const base=item?kind+'/'+item.id:kind;
  const heading=item?(isFunction?'编辑函数':'编辑 MCP 连接'):views[kind].button;
  const error=notice(), submit=el('button',{type:'submit',class:'primary'},item?'保存修改':'保存登记');
  const form=el('form',{class:'editor'},link('‹ 返回',base),el('h1',{},heading),fields.node,
    el('footer',{class:'editor-footer'},error,el('div',{class:'actions'},link('取消',base),submit)));
  form.onsubmit=async event=>{
    event.preventDefault();
    submit.disabled=true;
    error.textContent='';
    try{await save(fields.read());}
    catch(err){error.textContent=err.message;}
    finally{submit.disabled=false;}
  };
  return form;
}

export function referenceTable(refs, hasStep=false) {
  const headings=hasStep?['Agent','引用版本','节点'] : ['Agent','引用版本'];
  const body=el('tbody');
  for(const ref of refs){
    const path='agents/'+ref.id+'/v/'+ref.revision;
    body.append(el('tr',{},cell(link(ref.name||ref.key,path)),cell(link('v'+ref.revision,path)),
      hasStep?cell('第 '+ref.step_no+' 步'):null));
  }
  if(!refs.length)body.append(el('tr',{},el('td',{colspan:headings.length,class:'empty'},'暂无可见引用')));
  return catalogTable('Agent 引用',headings,body);
}

export function capabilityDetail(kind,item,related,api,refresh,functions=[]) {
  const isFunction=kind==='functions';
  const base=kind+'/'+item.id;
  const error=notice();
  const toggle=button(item.enabled?'停用':'启用',async()=>{
    toggle.disabled=true;
    try{await api('/'+base+'/enabled','PUT',{enabled:!item.enabled});await refresh();}
    catch(err){error.textContent=err.message;toggle.disabled=false;}
  });
  const facts=[
    ['函数标识',item.function_key],
    ['实现标识',item.impl_ref===item.function_key?'':item.impl_ref],
    ['输入与返回类型',item.signature],['用途',item.description]
  ].filter(([,value])=>value);
  const variables=(item.variables||[]).map(v=>v.name+'（'+(v.configured?'已配置':'待填写')+'）').join('、');
  const config=isFunction
    ?el('dl',{class:'agent-facts'},...facts.map(([label,value])=>el('div',{},el('dt',{},label),el('dd',{},value))))
    :el('div',{},el('pre',{class:'pre mcp-config-json'},JSON.stringify({[item.connection_key]:item.config_json},null,2)),
      variables?el('small',{class:'muted'},variables):null);

  const content=el('section',{class:'workspace agent-detail'},
    link('‹ '+capabilityTitle,kind),
    el('div',{class:'toolbar agent-heading-row'},el('h1',{},isFunction?item.name:item.connection_key),
      el('div',{class:'actions'},link('编辑',base+'/edit','agent-button'),toggle)),
    el('div',{class:'agent-heading-meta'},status(item.enabled),el('span',{},item.owner),isFunction?el('span',{},functions.includes(item.impl_ref)?'已接入试跑':'执行待接入'):null),
    error,el('div',{class:'agent-detail-body'},
      el('section',{class:'agent-detail-card'},el('h2',{},isFunction?'函数配置':'连接配置'),
        config),
      el('section',{class:'agent-detail-card'},
        el('h2',{},'引用的 Agent'),referenceTable(related,isFunction))));
  return content;
}
