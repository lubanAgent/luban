import {button,el,link,notice} from './controls.js';
import {trialPanel} from './trial.js';
import {inputDescription} from './agent-io.js';
import {flowDetail,reasoningLabel} from './editors.js';
import {revisionList} from './revision-list.js';
import {runTable} from './run-table.js';

const sections=[
  ['overview','概览'],
  ['config','配置'],
  ['debug','调试'],
  ['versions','版本']
];

function card(label,content) {
  return el('section',{class:'agent-detail-card'},el('h2',{},label),content);
}

function overview(item,recent) {
  const d=item.definition;
  const facts=[
    ['执行节点',(d.flow?.length||1)+' 个'],
    ['最新修订','v'+item.head_no],
    ['当前执行版本',item.execution_revision?'v'+item.execution_revision:'未指定'],
    ['Skill',(d.skills?.length??0)+' 个'],
    ['Tool',(d.tools?.length??0)+' 个']
  ];
  return el('div',{class:'agent-overview'},
    d.description?el('p',{class:'agent-description'},d.description):null,
    el('dl',{class:'agent-facts'},...facts.map(([label,value])=>
      el('div',{},el('dt',{},label),el('dd',{},value)))),
    card('最近执行',el('div',{},
      recent instanceof Error?el('p',{class:'notice',role:'alert'},recent.message):
        runTable(recent.map(run=>({...run,agent_id:item.id})),'#/agents/'+item.id),
      el('div',{class:'recent-run-link'},link('查看执行记录','runs?'+new URLSearchParams({agent_id:item.id}))))));
}

function bindingGroups(definition){
  const skills=new Map(),tools=new Map();
  function add(group,key,binding,node){
    if(!group.has(key))group.set(key,{...binding,nodes:new Set()});
    if(node)group.get(key).nodes.add(node);
  }
  function visit(source,node){
    for(const skill of source.skills||[])add(skills,skill.id+':'+skill.revision,skill,node);
    for(const id of source.tools||[])add(tools,id,{id},node);
  }
  visit(definition);
  for(const [index,step] of (definition.flow||[]).entries()){
    visit(step,(index+1)+'. '+(step.name||'未命名节点'));
  }
  return {skills,tools};
}

function bindingList(kind,bindings,resources){
  const isSkill=kind==='Skill',folder=isSkill?'skills':'tools';
  const entries=bindings.size?el('ul',{},...[...bindings.values()].map(binding=>{
    const resource=resources.find(entry=>entry.id===binding.id&&(!isSkill||entry.revision===binding.revision));
    const revision=binding.revision?el('span',{class:'badge'},'v'+binding.revision):null;
    const path=folder+'/'+binding.id+(binding.revision?'/v/'+binding.revision:'');
    const name=resource?link(resource.name,path):el('span',{},'#'+binding.id);
    const status=!resource?'不可见':resource.deleted?'已删除':!resource.enabled?'已停用':'';
    return el('li',{},
      el('div',{class:'agent-binding-title'},name,revision,status?el('span',{class:'muted'},status):null),
      resource?.description?el('p',{class:'agent-binding-description'},resource.description):null,
      binding.nodes.size?el('p',{class:'muted agent-binding-nodes'},'节点 '+[...binding.nodes].join('、')):null);
  })):el('p',{class:'muted agent-binding-empty'},'尚未绑定');
  return el('section',{class:'agent-bindings'},el('h3',{},kind,el('span',{class:'muted'},String(bindings.size))),entries);
}

function configuration(item) {
  const d=item.definition;
  const hasNodes=!!d.flow?.length;
  const {skills=[],tools=[],mcp_connections:mcp=[]}=item.bindings||{};
  const bindings=bindingGroups(d);
  const taskInput=card('任务输入',inputDescription(d.input_schema??{type:'string'}));
  const root=el('div',{class:'agent-config compact-config'});
  if(item.revision!==item.head_no){
    root.append(el('div',{class:'agent-history-banner'},'正在查看历史修订 v'+item.revision,
      link('查看最新配置','agents/'+item.id+'/config')));
  }
  const settings=[
    ['网关',d.baseUrl||'尚未设置'],['API Key',d.hasModelKey?'已配置':'待填写']
  ];
  if(!hasNodes)settings.push(['模型',d.model||'待配置'],['思考程度',reasoningLabel(d.reasoningEffort)],
    ['最大轮次',(d.maxLoopCount??5)+' 轮']);
  const model=card(hasNodes?'模型连接':'模型配置',el('dl',{class:'compact-config-facts'},
    ...settings.map(([label,value])=>el('div',{},el('dt',{},label),el('dd',{},value)))));
  root.append(el('div',{class:'compact-config-grid'},taskInput,hasNodes&&d.flow.every(n=>n.type==='function')?null:model),
    card('绑定资源',el('div',{class:'agent-binding-columns'},
      bindingList('Skill',bindings.skills,skills),
      bindingList('Tool',bindings.tools,tools),
      d.mcp_connections?.length?el('section',{class:'agent-bindings'},el('h3',{},'MCP',el('span',{class:'muted'},String(d.mcp_connections.length))),
        ...d.mcp_connections.map(id=>{
          const conn=mcp.find(x=>x.id===id);
          return el('div',{class:'agent-binding-title'},conn?link(conn.name,'mcp-connections/'+id):'连接 #'+id,
            conn&&!conn.enabled?el('small',{class:'muted'},'已停用'):null);
        })):null)));
  if(hasNodes){
    root.append(card('执行节点（'+(d.flow?.length??0)+'）',flowDetail(d.flow,skills,tools,mcp)));
  }else{
    root.append(card('提示词',el('pre',{class:'pre agent-config-prompt'},d.prompt)));
  }
  if(d.output_schema!=null){
    root.append(el('details',{class:'agent-detail-card config-disclosure'},el('summary',{},'结构化输出'),
      el('pre',{class:'pre'},JSON.stringify(d.output_schema,null,2))));
  }
  return root;
}

function versionList(item,base,versions,selectExecution,api,editable) {
  const executionRevision=item.execution_revision;
  return el('div',{},el('p',{class:'muted revision-hint'},
    (executionRevision?'':'尚未指定执行版本。')+'API 未指定版本时使用这里选定的版本。'),
    revisionList(base,item.head_no,versions,'查看配置',{executionRevision,selectExecution,resourceName:item.name,api,editable}));
}

export function agentDetail({item,tab,versions,api,editable,recent,debugRun,useCases,selectExecution,toggleEnabled}) {
  const base='agents/'+item.id;
  const historical=item.revision!==item.head_no;
  const error=notice();
  const actions=el('div',{class:'actions agent-heading-actions'});
  if(editable&&item.enabled)actions.append(link(historical?'基于此版编辑':item.draft_id?'继续编辑':'编辑配置',
    base+'/edit'+(historical?'?base='+item.revision:''),'agent-button primary'));
  if(editable){
    const status=button(item.enabled?'停用':'启用',async()=>{
      status.disabled=true;
      error.textContent='';
      try{await toggleEnabled();}catch(err){error.textContent=err.message;}
      finally{status.disabled=false;}
    });
    actions.append(status);
  }
  const header=el('header',{class:'agent-detail-heading'},
    link('‹ 智能体管理','agents'),el('div',{class:'toolbar agent-heading-row'},el('h1',{},item.name),actions),
    el('div',{class:'agent-heading-meta'},
      el('span',{class:'badge'},item.deleted?'已删除':item.enabled?'启用':'已停用'),
      el('span',{},(historical?'历史修订 v':'最新修订 v')+item.revision),
      el('span',{},item.owner+' · '+item.key)),error);
  const nav=el('nav',{class:'agent-detail-nav','aria-label':'Agent 详情'});
  for(const [key,label] of sections){
    const path=key==='debug'?base+'/v/'+item.revision+'/debug':key==='overview'?base:key==='config'&&historical?base+'/v/'+item.revision:base+'/'+key;
    nav.append(el('a',{href:'#/'+path,'aria-current':key===tab?'page':undefined},label));
  }
  let content;
  switch(tab){
    case 'config': content=configuration(item);break;
    case 'versions': content=versionList(item,base,versions,editable?selectExecution:undefined,api,editable);break;
    case 'debug': content=trialPanel(item,api,{editable,versions,debugRun,useCases});break;
    default: content=overview(item,recent);
  }
  return el('article',{class:'workspace agent-detail hosted-agent-detail'},header,nav,el('div',{class:'agent-detail-body'},content));
}
