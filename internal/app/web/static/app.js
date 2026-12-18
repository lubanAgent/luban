import {taskDetail} from './run-table.js';
import {runHistoryPage} from './run-history.js';
import {agentDetail} from './agent-detail.js';
import {el, link, button, field, text, area, notice} from './controls.js';
import {catalogListing} from './catalog-list.js';
import {skillDetail} from './skill-detail.js';
import {skillEditor} from './skill-editor.js';
import {skillFilePath} from './skill-files.js';
import {agentDesigner} from './editors.js';
import {modelRegistry} from './model-registry.js';
import {toolEditor} from './tool-editor.js';
import {capabilityListing, capabilityDetail, capabilityEditor, capabilityTabs, capabilityTitle, referenceTable, toolSource} from './capabilities.js';
const app = document.querySelector('#app');
const labels = {agents:'智能体管理', runs:'任务记录', skills:capabilityTitle};
const capabilityKinds = ['skills','tools','functions','mcp-connections'];
const apiRoot = './api/hosted/v1';
const tokenKey = 'luban.token:' + location.pathname;
const credential = sessionStorage.getItem(tokenKey);
let identity, page, serial = 0;

const go = path => { location.hash='/'+path; };
async function api(path, method='GET', body, binary=false) {
  const headers = credential ? {Authorization:'Bearer '+credential} : {'X-Luban-Workbench':'1'};
  if(body !== undefined) headers['Content-Type']='application/json';
  const response=await fetch(apiRoot+path,{method,headers,body:body===undefined?undefined:JSON.stringify(body)});
  if(response.status===204) return;
  if(response.ok && binary) return response.blob();
  const json=await response.json();
  if(!response.ok) {
    if(response.status===401){
      sessionStorage.removeItem(tokenKey);
      login();
      throw Error('请重新登录');
    }
    const error=Error(json.error || '服务暂不可用');
    if(json.run_id)error.runId=json.run_id;
    throw error;
  }
  return json;
}
function login() {
  ++serial;
  const token=el('input',{type:'password',required:true,autocomplete:'off',placeholder:'输入工作台成员凭据'});
  const form=el('form',{class:'login-card',onsubmit:event=>{
    event.preventDefault();
    if(!token.value.trim()) return;
    sessionStorage.setItem(tokenKey,token.value.trim());
    location.reload();
  }},el('div',{class:'brand'},el('span',{class:'mark'},'鲁'),'鲁班'),
    el('h1',{},'登录工作台'),field('成员凭据',token),
    credential?el('p',{class:'notice',role:'alert'},'凭据无效或已失效，请重新输入。'):null,
    el('button',{class:'primary',type:'submit'},'登录'));
  app.replaceChildren(el('main',{class:'login'},form));
  token.focus();
}
function shell(kind,wide) {
  const nav=el('aside',{},el('div',{class:'brand'},el('span',{class:'mark'},'鲁'),'鲁班'));
  for(const [key,label] of Object.entries(labels)){
    const active=key==='skills'?capabilityKinds.includes(kind):kind===key;
    const entry=link(label,key,'nav '+(active?'selected':''));
    if(active)entry.setAttribute('aria-current','page');
    nav.append(entry);
  }
  if(identity.member.role_code==='admin') nav.append(link('智能体可用模型管理','models','nav '+(kind==='models'?'selected':'')));
  nav.append(el('div',{class:'foot'},identity.member.login_name,credential?button('退出',()=>{sessionStorage.removeItem(tokenKey);location.reload();}):null));
  page=el('main',{class:wide?'content catalog-content':'content'});
  page.append(el('p',{class:'muted',role:'status'},'正在加载…'));
  app.replaceChildren(el('div',{class:'shell'},nav,page));
}
function toolDetail(item,view) {
  const d=item.definition, base='tools/'+item.id;
  const refs=view==='references';
  const wrap=el('section',{class:'workspace agent-detail'},link('‹ '+capabilityTitle,'tools'));
  const error=notice(), actions=el('div',{class:'actions'});
  const editable=item.owner_id===identity.member.id||identity.member.role_code==='admin';
  if(editable){
    if(!item.managed_tool&&d.kind!=='mcp')actions.append(link('编辑',base+'/edit','agent-button'));
    actions.append(button(item.enabled?'停用':'启用',async()=>{try{await api('/'+base+'/enabled','PUT',{enabled:!item.enabled});route();}catch(e){error.textContent=e.message;}}));
  }
  const tabs=el('nav',{class:'agent-detail-nav','aria-label':'Tool 详情'},...[
    ['配置',base,!refs],['Agent 引用',base+'?view=references',refs]
  ].map(([label,path,current])=>el('a',{href:'#/'+path,'aria-current':current?'page':undefined},label)));
  const facts=[['工具名',d.impl_ref],['引用标识',item.key],['来源',toolSource(d.kind)],
    ['操作类型',d.access_mode==='write'?'写入':'只读']];
  const configuration=el('div',{},
    el('section',{class:'agent-detail-card'},el('h2',{},'Tool 配置'),d.description?el('p',{},d.description):null,
      el('dl',{class:'agent-facts'},...facts.map(([label,value])=>el('div',{},el('dt',{},label),el('dd',{},value))))),
    el('section',{class:'agent-detail-card'},el('h2',{},'输入参数'),el('pre',{class:'pre'},JSON.stringify(d.input_schema,null,2))));
  wrap.append(el('div',{class:'toolbar agent-heading-row'},el('h1',{},item.name),actions),
    el('div',{class:'agent-heading-meta'},el('span',{class:'badge'},item.enabled?'已启用':'已停用'),
      el('span',{},item.owner),el('span',{},d.kind==='system'?(item.key==='read_skill_file'&&!identity.attachments?'执行依赖未就绪':'已接入试跑'):identity.go_tools.includes(item.key)&&item.key===d.impl_ref?'已接入试跑':'执行待接入')),
    error,tabs,el('div',{class:'agent-detail-body'},refs?referenceTable(item.references??[]):configuration));
  return wrap;
}
async function registryPage(kind,id,action,admin) {
  if(!id)return capabilityListing(kind,await api('/'+kind),admin,go,api);
  const item=id==='new'?null:await api('/'+kind+'/'+id);
  if(id==='new'||action==='edit'){
    return capabilityEditor(kind,item,async data=>{
      const result=await api('/'+kind+(item?'/'+item.id:''),item?'PATCH':'POST',data);
      go(kind+'/'+result.id);
    },api);
  }
  const related=await api('/'+kind+'/'+id+'/references');
  return capabilityDetail(kind,item,related,api,route,identity.go_functions);
}
function documentURL(item,path){
  return '/skills/'+item.id+'/revisions/'+item.revision+'/file?path='+encodeURIComponent(path);
}
async function readTextDocument(item,path){return (await api(documentURL(item,path)+'&format=text')).text;}
async function renderMarkdown(markdown){return (await api('/skills/markdown-preview','POST',{markdown})).html;}
function agentEditor(item,skills,tools,models,functions,mcpConnections){
  const d=item?.definition||{}, base=item?'agents/'+item.id:'agents', back=item?base+'/config':base;
  const form=el('form',{class:'editor resource-editor agent-editor'},
    link('‹ 返回',back),el('h1',{},item?'编辑 Agent':'新建 Agent'));
  const name=text(d.name,true),description=area(d.description,1);
  name.placeholder='例如：摘要生成';
  description.placeholder='例如：整理会议结论和待办事项';
  const gateway=el('input',{type:'url',value:d.baseUrl||'',placeholder:'https://gateway.example.com/v1',autocomplete:'off'});
  const key=el('input',{type:'password',autocomplete:'new-password',placeholder:d.hasModelKey?'已配置，留空沿用':'填写后可试跑'});
  const withToolAvailability=items=>items.map(tool=>{
    const unavailableReason=
      tool.key==='read_skill_file'&&!identity.attachments?'附件存储未配置':tool.kind==='go'&&!identity.go_tools.includes(tool.key)?'实现未部署':'';
    return {...tool,unavailableReason};
  });
  const designer=agentDesigner(d,skills,withToolAvailability(tools),models,{
    ...functions,
    async refresh(){
      const catalog=await functions.refresh();
      return {...catalog,tools:withToolAvailability(catalog.tools)};
    }
  },source=>{
    if(!name.value)name.value=source.description || source.appKey;
    if(!description.value)description.value=source.description;
  },!item,mcpConnections);
  form.append(el('section',{class:'agent-editor-card agent-basics'},el('h2',{},'基础信息'),
    el('div',{class:'basic-fields'},field('Agent 名称',name),field('用途（可选）',description))),
    el('section',{class:'agent-editor-card'},el('h2',{},'模型连接'),
      el('div',{class:'basic-fields'},field('网关地址（baseUrl）',gateway),field('API Key',key))),designer.node);
  const error=notice(),submit=el('button',{class:'primary'},item?'保存新修订':'创建 Agent');
  form.append(el('footer',{class:'editor-footer'},error,el('div',{class:'actions'},link('取消',back),submit)));
  form.onsubmit=async e=>{e.preventDefault();submit.disabled=true;error.textContent='';
    try{
      const data={base:item?.revision||0,name:name.value,description:description.value,baseUrl:gateway.value.trim(),apiKey:key.value,...designer.read()};
      if(item)data.key=item.key;
      const result=await api('/'+base+(item?'/revisions':''),'POST',data);
      go('agents/'+result.id+'/config');
    }catch(err){error.textContent=err.message;}finally{submit.disabled=false;}
  };
  return form;
}
async function route(){
  const ticket=++serial;
  try{
    identity=await api('/me');if(ticket!==serial)return;
    const [routePath,query]=location.hash.replace(/^#\/?/,'').split('?');
    const [kind='agents',id,action,revision,revisionTab]=routePath.split('/').filter(Boolean);
    const params=new URLSearchParams(query);
    const admin=identity.member.role_code==='admin';
    shell(kind,!id&&(kind==='agents'||kind==='runs'||capabilityKinds.includes(kind)));let view;
    if(kind==='workbench'){
      location.replace(id&&/^\d+$/.test(id)?'#/agents/'+id+'/debug':'#/agents');
      return;
    }
    if(kind==='agents'&&/^\d+$/.test(id)&&(action==='runs'||action==='v'&&revisionTab==='runs')){
      const filters=new URLSearchParams({agent_id:id});
      if(action==='v'&&/^\d+$/.test(revision))filters.set('revision',revision);
      location.replace('#/runs?'+filters);
      return;
    }
    if(kind==='runs'&&id&&action){
      const back=params.get('back')||'';
      const returnTo=/^#\/agents\/\d+(?:\/(?:v\/\d+\/)?(?:runs|debug))?(?:\?run=run_[a-f0-9]{32})?$|^#\/runs(?:\?[^#]*)?$/.test(back)?back:'#/runs';
      view=taskDetail(id,decodeURIComponent(action),api,returnTo);
    }
    else if(kind==='models'&&!id){view=modelRegistry(await api('/models'),admin,api);}
    else if(kind==='runs'){
      view=runHistoryPage(await api('/agents'),params,api,go);
    }
    else if(kind==='functions'||kind==='mcp-connections'){
      view=await registryPage(kind,id,action,admin);
    }
    else if(!['agents','skills','tools'].includes(kind)){go('agents');return;}
    else if(!id){
      const items=await api('/'+kind+'?view=management');
      view=kind==='tools'?capabilityListing(kind,items,admin,go,api):catalogListing(kind,items,go,api,
        kind==='skills'?{title:capabilityTitle,tabs:capabilityTabs(kind,admin)}:undefined);
    }
    else{
      const editing=id==='new'||action==='edit';
      let tab=action==='v'?(revisionTab==='debug'?'debug':'config'):action||'overview';
      if(kind==='skills'){
        const skillTab=action==='v'?revisionTab:action;
        tab=['overview','versions','references'].includes(skillTab)?skillTab:'files';
      }
      const configuring=kind==='agents'&&!editing&&tab==='config';
      const needsBindings=kind==='agents'&&editing;
      const [item,skills,tools,versions,models,skillReferences,functions,mcpConnections]=await Promise.all([
        id==='new'?null:api('/'+kind+'/'+id+(action==='v'?'/revisions/'+revision:'')+(configuring?'?view=configuration':'')),
        needsBindings?api('/skills'):[],
        needsBindings?api('/tools'):[],
        kind!=='tools'&&['versions','debug'].includes(tab)?api('/'+kind+'/'+id+'/revisions'):[],
        kind==='agents'&&editing?api('/models'):[],
        kind==='skills'&&tab==='references'?api('/skills/'+id+'/references'):[],
        kind==='agents'&&editing?api('/functions'):[],
        needsBindings&&admin?api('/mcp-connections'):[]
      ]);
      if(editing&&item?.deleted){
        go(kind+'/'+item.id);
        return;
      }else if(kind==='skills'&&editing){
        view=skillEditor({item,path:params.get('file'),section:params.get('section'),storage:identity.attachments,renderMarkdown,
          readText:path=>readTextDocument(item,path),
          importMarkdown:markdown=>api('/skills/import-preview','POST',{markdown}),
          save:async (data,path)=>{
            const result=await api(item?'/skills/'+item.id+'/revisions':'/skills','POST',data);
            go(skillFilePath('skills/'+result.id,path));
          }});
      }else if(editing&&kind==='tools'){
        view=toolEditor(item,async data=>{
          const result=await api(item?'/tools/'+item.id:'/tools',item?'PATCH':'POST',data);
          go('tools/'+result.id);
        });
      }else if(editing){
        view=agentEditor(item,skills,tools,models.map(model=>model.name),{
          items:functions,
          async create(data){
            const created=await api('/functions','POST',data);
            functions.push(created);
            return created;
          },
          async refresh(){
            const [nextSkills,nextTools,nextModels,nextFunctions]=await Promise.all([
              api('/skills'),api('/tools'),api('/models'),api('/functions')
            ]);
            return {skills:nextSkills,tools:nextTools,models:nextModels.map(model=>model.name),functions:nextFunctions};
          }
        },mcpConnections);
      }else if(kind==='agents'){
        const recent=tab==='overview'?await api('/agents/'+id+'/runs?limit=5').catch(error=>error):[];
        view=agentDetail({item,tab,versions,api,recent,debugRun:params.get('run'),useCases:params.get('source')==='cases',
          editable:!item.deleted&&(item.owner_id===identity.member.id||admin),
          selectExecution:async revision=>{
            const origin=location.hash;
            await api('/agents/'+id+'/execution-revision','PUT',{revision});
            if(location.hash===origin)await route();
          },
          toggleEnabled:async()=>{
            await api('/agents/'+id+'/enabled','PUT',{enabled:!item.enabled});
            await route();
          }});
      }else if(kind==='skills'){
        view=skillDetail({item,tab,versions,skillReferences,path:params.get('file'),renderMarkdown,
          editable:!item.deleted&&(item.owner_id===identity.member.id||admin),
          readText:path=>readTextDocument(item,path),
          download:async path=>{location.assign((await api(documentURL(item,path))).url);},
          toggleEnabled:async()=>{
            await api('/skills/'+id+'/enabled','PUT',{enabled:!item.enabled});
            await route();
          }});
      }else{
        view=toolDetail(item,params.get('view'));
      }
    }
    if(ticket===serial)page.replaceChildren(view);
  }catch(err){
    if(ticket!==serial)return;
    const target=identity && page ? page : app;
    target.replaceChildren(el('p',{class:'notice',role:'alert'},err.message),button('重新加载',()=>location.reload()));
  }
}
window.addEventListener('hashchange',route);
route();
