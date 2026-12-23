import {button,el,link,notice,catalogTable} from './controls.js';
import {revisionList} from './revision-list.js';
import {skillFiles,skillFilePath} from './skill-files.js';

function overview(item) {
  const refs=item.references||[];
  return el('div',{},
    el('section',{class:'agent-detail-card'},el('h2',{},'适用场景'),
      el('p',{class:'agent-description'+(item.definition.description?'':' muted')},item.definition.description||'未填写适用场景')),
    el('section',{class:'agent-detail-card'},el('h2',{},'引用此修订的 Agent'),
      refs.length?el('ul',{class:'skill-references'},...refs.map(ref=>el('li',{},
        link(ref.name||ref.key,'agents/'+ref.id+'/v/'+ref.revision),
        el('small',{},'Agent v'+ref.revision+(ref.agent_deleted?'（已删除）':'')+' · Skill v'+item.revision)))):
      el('p',{class:'muted'},'暂无可见引用'),link('查看全部 Agent 引用','skills/'+item.id+'/references')));
}

function references(item,rows) {
  const headings=['Agent','Agent 修订','绑定的 Skill 修订'];
  const body=el('tbody',{},...rows.map(ref=>el('tr',{},
      el('td',{},el('strong',{},ref.name||ref.key)),
      el('td',{},link('v'+ref.revision,'agents/'+ref.id+'/v/'+ref.revision),
        el('small',{},ref.agent_deleted?'智能体已删除':ref.latest?'最新修订':'历史修订')),
      el('td',{},link('v'+ref.skill_revision,'skills/'+item.id+'/v/'+ref.skill_revision)))));
  if(!rows.length)body.append(el('tr',{},el('td',{colspan:headings.length,class:'empty'},'暂无可见的 Agent 修订引用此 Skill。')));
  return catalogTable('Agent 引用列表',headings,body);
}

export function skillDetail({api,item,tab,versions,skillReferences,path,editable,toggleEnabled,readText,download,renderMarkdown}) {
  const base='skills/'+item.id;
  const historical=item.revision!==item.head_no;
  const canEdit=editable&&!historical&&item.enabled;
  const revisionPath=historical?base+'/v/'+item.revision:base;
  const error=notice(), actions=el('div',{class:'actions agent-heading-actions'});
  if(editable&&item.enabled)actions.append(link(historical?'基于此版编辑':item.draft_id?'继续编辑':'开发 Skill',
    base+'/edit'+(historical?'?base='+item.revision:''),'agent-button'));
  if(editable&&tab==='overview'){
    if(canEdit)actions.append(link('编辑基本信息',base+'/edit?section=info','agent-button primary'));
    const status=button(item.enabled?'停用':'启用',async()=>{
      status.disabled=true;error.textContent='';
      try{await toggleEnabled();}catch(err){error.textContent=err.message;}finally{status.disabled=false;}
    });
    actions.append(status);
  }
  const header=el('header',{class:'agent-detail-heading'},link('‹ Skill 管理','skills'),
    el('div',{class:'toolbar agent-heading-row'},el('h1',{},item.name),actions),
    el('div',{class:'agent-heading-meta'},el('span',{class:'badge'},item.deleted?'已删除':item.enabled?'启用':'已停用'),
      el('span',{},'v'+item.revision),el('span',{},item.owner+' · '+item.key)),error);
  const nav=el('nav',{class:'agent-detail-nav','aria-label':'Skill 详情'});
  for(const [key,label,path] of [['files','文件',revisionPath],['overview','概览',revisionPath+'/overview'],
    ['versions','修订',base+'/versions'],['references','Agent 引用',base+'/references']]){
    nav.append(el('a',{href:'#/'+path,'aria-current':key===tab?'page':undefined},label));
  }

  const body=el('div',{class:'agent-detail-body'});
  if(historical)body.append(el('div',{class:'agent-history-banner'},'正在查看历史修订 v'+item.revision,link('查看最新文件',base)));
  if(tab==='overview')body.append(overview(item));
  else if(tab==='versions')body.append(revisionList(base,item.head_no,versions,'查看文件',{api,editable}));
  else if(tab==='references')body.append(references(item,skillReferences));
  else body.append(skillFiles({instructions:item.definition.instructions,attachments:item.attachments,path,
    readText,download,renderMarkdown,editPath:canEdit?file=>skillFilePath(base+'/edit',file):null}).node);
  return el('article',{class:'workspace skill-detail'},header,nav,body);
}
