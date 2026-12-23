import {taskProgressPanel} from './task-progress.js';
import {decide,preview} from './draft.js';
import {el,link,field,area,catalogTable,button,notice as errorBox} from './controls.js';

const runColumns=['Run ID','输入参数','状态','版本','开始时间','耗时','Token 用量','操作'];
const statusLabels={queued:'排队中',running:'执行中',waiting:'等待补充',success:'成功',error:'失败',stopped:'已停止',interrupted:'已中断'};

export function tokenCounts(usage){
  const counts=el('div',{class:'trial-token-usage'});
  for(const [key,label] of [['input','输入'],['output','输出'],['cached','缓存']]){
    const value=usage?.[key];
    const reported=value?.reported||0;
    const partial=reported>0 && reported<usage.model_calls;
    const text=reported ? value.tokens.toLocaleString('zh-CN')+(partial?'（部分）':'') : '—';
    const title=key==='cached'?'缓存命中 Token（包含在输入中）':label+' Token';
    counts.append(el('span',{title:title+(reported?'':' · 未记录')},
      el('small',{},label),' ',text));
  }
  return counts;
}

export function duration(ns){
  if(ns==null)return '—';
  if(ns<1e9)return (ns/1e6).toFixed(1)+' 毫秒';
  if(ns<60e9)return (ns/1e9).toFixed(2)+' 秒';
  return Math.floor(ns/60e9)+' 分 '+Math.floor((ns%60e9)/1e9)+' 秒';
}

export function traceLink(agent,run,revision,compact=false,returnTo='',attempt='',label='查看 Trace'){
  const params=new URLSearchParams({agent,run,revision});
  if(returnTo)params.set('back',returnTo);
  if(attempt)params.set('attempt',attempt);
  return el('a',{href:'./trace/?'+params,class:compact?'trial-action':'agent-button'},label);
}

export function runOutput(output,api){
  if(output==null)return el('p',{class:'muted'},'该记录未保存输出');
  if(typeof output!=='string')return el('pre',{class:'pre'},JSON.stringify(output,null,2));
  if(!output.trim())return el('p',{class:'muted'},'本次执行没有输出');

  const preview=el('article',{class:'markdown-preview trial-output'},el('p',{class:'muted'},'正在渲染预览…'));
  api('/skills/markdown-preview','POST',{markdown:output}).then(({html})=>{
    const template=document.createElement('template');
    template.innerHTML=html;
    for(const image of template.content.querySelectorAll('img')){
      image.replaceWith(document.createTextNode(image.alt));
    }
    for(const anchor of template.content.querySelectorAll('a[href]')){
      const href=anchor.getAttribute('href');
      if(/^https?:\/\//i.test(href)){
        anchor.target='_blank';
        anchor.rel='noopener noreferrer';
      }else if(href.startsWith('#')){
        anchor.addEventListener('click',event=>{
          event.preventDefault();
          try{
            const id=decodeURIComponent(href.slice(1));
            [...preview.querySelectorAll('[id]')].find(heading=>heading.id===id)?.scrollIntoView({block:'nearest'});
          }catch{}
        });
      }else{
        anchor.replaceWith(...anchor.childNodes);
      }
    }
    preview.replaceChildren(template.content);
  }).catch(()=>{
    preview.replaceChildren(el('p',{class:'muted'},'Markdown 预览暂不可用'),el('pre',{class:'pre'},output));
  });
  return preview;
}

export function taskPath(agent,run,returnTo=''){
  const query=returnTo?new URLSearchParams({back:returnTo}):null;
  return 'runs/'+encodeURIComponent(agent)+'/'+encodeURIComponent(run)+(query?'?'+query:'');
}

export function checkpointLink(agent,cp,revision,label='调试此节点'){
  const query=new URLSearchParams({run:cp.run_id,trace:cp.trace_run_id,node:cp.node_uid,visit:cp.visit_no||1});
  if(Number(revision)>0)query.set('base',revision);
  return link(label,'agents/'+agent+'/edit?'+query,'trial-action');
}

function actionRequest(action,api,endpoint){
  const error=errorBox(),mock=area('',2);
  mock.placeholder='输入合法 JSON，例如 {"ok": true}';
  const choices=el('div',{class:'actions'});
  const detail=[action.kind,action.node_uid?'节点 '+action.node_uid:'',action.expires_unix?'确认截止 '+new Date(action.expires_unix*1000).toLocaleTimeString():''].filter(Boolean).join(' · ');
  for(const [id,title] of [['deny','拒绝'],['mock','使用模拟结果'],['approve','确认本次真实写入']]){
    choices.append(button(title,async()=>{
      if(id==='approve'&&!await decide('确认真实写入',el('div',{},
        el('strong',{},action.name),el('p',{},detail),el('pre',{class:'pre'},preview(action.input)),
        el('p',{},'此操作可能修改外部系统。授权仅对本次调用有效。')),'允许本次写入'))return;
      if(!choices.isConnected||Date.now()>=action.expires_unix*1000){error.textContent='确认已失效，请重新运行。';return;}
      for(const b of choices.children)b.disabled=true;
      try{
        const output=id==='mock'?JSON.parse(mock.value):undefined;
        await api(endpoint+'/actions/'+encodeURIComponent(action.action_id)+'/decision','POST',{decision:id,output});
        choices.replaceChildren(el('small',{},'决定已提交，等待执行结果…'));
      }catch(err){error.textContent=err.message;for(const b of choices.children)b.disabled=false;}
    }));
  }
  return el('section',{class:'action-review'},el('strong',{},action.name+' · 等待确认'),el('small',{},detail),
    el('pre',{class:'pre'},preview(action.input)),field('模拟返回值（可选）',mock),error,choices);
}

export function taskDetail(agent,run,api,returnTo,{inline=false,onResult,skill=false}={}){
  const current=location.hash;
  const endpoint=(skill?'/skills/':'/agents/')+encodeURIComponent(agent)+'/runs/'+encodeURIComponent(run);
  const identity=el('div',{class:'agent-heading-meta'},el('code',{class:'trial-run-id'},run));
  const traces=el('div',{class:'actions task-traces'});
  const notice=el('p',{class:'muted task-refresh-note',role:'status'},'正在读取任务…');
  const facts=el('dl',{class:'agent-facts task-facts',hidden:true});
  const progressPanel=taskProgressPanel();
  const outcomeTitle=el('h2');
  const outcomeBody=el('div',{'aria-live':'polite'});
  const outcome=el('section',{class:'agent-detail-card task-result',hidden:true},outcomeTitle,outcomeBody);
  const inputBody=el('div');
  const input=el('details',{class:'agent-detail-card task-input',hidden:true},el('summary',{},'完整输入参数'),inputBody);
  const header=inline?el('div',{class:'toolbar debug-task-heading'},el('h2',{},'本次试跑'),
    skill?null:link('查看详情',taskPath(agent,run,returnTo),'agent-button')):
    el('div',{class:'toolbar agent-heading-row'},el('h1',{},'任务详情'),traces);
  const root=el('section',{class:inline?'task-detail debug-task':'workspace agent-detail task-detail'},
    inline?null:link('‹ 返回',returnTo.slice(2)),header,
    identity,inline&&!skill?traces:null,notice,facts,progressPanel.node,outcome,inline?null:input);
  const active=()=>root.isConnected&&location.hash===current;
  let failures=0, lastState='', lastInput='', lastStatus='', loaded=false;
  function supplement(reply){
    const pending=reply.request;
    const inputs=new Map();
    const question=area('',4);
    question.required=true;
    const form=el('form',{class:'task-supplement'},pending.question?el('p',{},pending.question):null);
    if(pending.fields?.length){
      for(const spec of pending.fields){
        const input=area('',2);
        input.required=true;
        inputs.set(spec.key,input);
        form.append(field(spec.title,input));
      }
    }else form.append(field('补充材料',question));
    const submit=el('button',{class:'primary'},'补充并继续');
    const error=el('p',{class:'notice',role:'alert'});
    form.append(submit,error);
    form.onsubmit=async event=>{
      event.preventDefault();
      if(submit.disabled)return;
      submit.disabled=true;
      error.textContent='';
      try{
        const input=inputs.size?Object.fromEntries([...inputs].map(([key,node])=>[key,node.value])):question.value;
        await api(endpoint+'/supplement','POST',{turn:reply.turn,input});
        if(active())await load();
      }catch(err){
        error.textContent=err.message;
        submit.disabled=false;
      }
    };
    return form;
  }
  function render(reply){
    const meta=reply.run;
    progressPanel.update(reply.progress,meta.status);
    lastStatus=meta.status;
    const inputState=JSON.stringify([reply.input,reply.answers]);
    if(inputState!==lastInput){
      lastInput=inputState;
      input.hidden=false;
      inputBody.replaceChildren(el('pre',{class:'pre'},reply.input_expired?'调试输入已过期，仍可查看结果和 Trace。':reply.input||'该记录未保存输入参数'),
        ...(reply.answers||[]).map(entry=>el('div',{},el('h3',{},entry.question),el('pre',{class:'pre'},entry.answer))));
    }
    const action=reply.action;
    const state=[meta.status,reply.turn,reply.traces?.length,action?.action_id,action?.state].join(':');
    if(state===lastState)return;
    lastState=state;
    onResult?.(reply);
    identity.replaceChildren(el('strong',{},meta.agent_name),el('code',{class:'trial-run-id'},run));
    if(reply.replay_run_id)identity.append(link('来源 Run '+reply.replay_run_id,taskPath(agent,reply.replay_run_id,returnTo),'trial-run-id'));
    const ids=reply.traces;
    traces.replaceChildren(...(ids?ids.map((id,index)=>
      traceLink(agent,run,meta.revision,false,current,id,ids.length>1?'第 '+(index+1)+' 次 Trace':'查看 Trace'))
      :reply.turn?[]:[traceLink(agent,run,meta.revision,false,current)]));
    const info=[
      ['状态',statusLabels[meta.status]||meta.status||'未知'],
      ['版本',Number(meta.revision)?'v'+meta.revision:'草稿'],
      ['提交时间',new Date(meta.started_at).toLocaleString('zh-CN',{hour12:false})],
      ['执行耗时',meta.duration_ns?duration(meta.duration_ns):'—'],
      ['Token 用量',tokenCounts(meta.token_usage)]
    ];
    facts.hidden=false;
    facts.replaceChildren(...info.map(([label,value])=>el('div',{},el('dt',{},label),el('dd',{},value))));
    const waiting=meta.status==='waiting'&&reply.request;
    const running=['queued','running'].includes(meta.status);
    outcome.hidden=false;
    const pending=action&&action.state==='pending';
    outcomeTitle.textContent=pending?'写入确认':waiting?'需要补充材料':running?'任务状态':'执行结果';
    const result=pending?actionRequest(action,api,endpoint):waiting?supplement(reply):running?
      el('p',{class:'muted'},'任务在后台执行。可以关闭页面，稍后从任务记录回来查看。'):
      reply.error?el('p',{class:'notice',role:'alert'},reply.error):runOutput(reply.output,api);
    outcomeBody.replaceChildren(result);
    if(reply.simulated)outcomeBody.prepend(el('p',{class:'badge'},'含模拟结果 · 未验证真实写入'));
    if(reply.check)outcomeBody.append(el('p',{},'用例检查 · '+preview(reply.check)));
    if((running||waiting)&&!onResult){
      const stop=button('停止运行',async()=>{
        try{stop.disabled=true;await api(endpoint+'/stop','POST',{});await load();}
        catch(err){notice.hidden=false;notice.textContent=err.message;stop.disabled=false;}
      });
      outcomeBody.append(stop);
    }
    if(!inline&&!running){
      const row=el('div',{class:'actions'});
      outcomeBody.append(row);
      api(endpoint+'/checkpoints').then(items=>{
        if(!row.isConnected)return;
        if(!['single','suffix'].includes(reply.scope))row.append(link('用这次输入调试',
          'agents/'+agent+'/edit?'+new URLSearchParams({run,...(Number(meta.revision)?{base:meta.revision}:{})}),'trial-action'));
        for(const cp of items||[]){
          const index=(reply.traces||[]).indexOf(cp.trace_run_id);
          const label=(reply.traces?.length>1?'第 '+(index+1)+' 次 · ':'')+'调试第 '+cp.step_no+' 步';
          row.append(checkpointLink(agent,cp,meta.revision,label));
        }
      }).catch(()=>{});
    }
    if(reply.artifacts?.length){
      const files=el('ul',{});
      reply.artifacts.forEach((file,index)=>{
        const error=el('span',{class:'muted',role:'status'});
        const download=el('button',{type:'button',class:'trial-action',onclick:async()=>{
          download.disabled=true;
          error.textContent='';
          try{
            const fileData=await api(endpoint+'/artifacts/'+index,'GET',undefined,true);
            const url=URL.createObjectURL(fileData);
            const anchor=el('a',{href:url,download:file.name});
            document.body.append(anchor);
            anchor.click();
            anchor.remove();
            setTimeout(()=>URL.revokeObjectURL(url),1000);
          }catch(err){error.textContent=err.message;}
          finally{download.disabled=false;}
        }},'下载 '+file.name);
        files.append(el('li',{},download,error));
      });
      outcomeBody.append(files);
    }
    if(reply.trace_warning)outcomeBody.append(el('p',{class:'muted'},reply.trace_warning));
  }
  async function load(progressOnly=false){
    if(!active())return;
    try{
      if(progressOnly){
        const snapshot=await api(endpoint+'/progress');
        if(!active())return;
        if(snapshot.status===lastStatus&&!snapshot.action&&!lastState.includes('pending')){
          progressPanel.update(snapshot.progress,snapshot.status);
          failures=0;
          notice.hidden=true;
          setTimeout(()=>load(true),1000);
          return;
        }
      }
      const reply=await api(endpoint+'/result');
      if(!active())return;
      loaded=true;
      failures=0;
      notice.hidden=true;
      render(reply);
      if(['queued','running'].includes(reply.run.status))setTimeout(()=>load(Boolean(reply.turn)),1000);
    }catch(err){
      if(!active())return;
      failures++;
      if(failures<3)setTimeout(()=>load(progressOnly),1500);
      else {
        notice.hidden=false;
        notice.replaceChildren(loaded?'暂时无法刷新进度。':err.message,
          el('button',{type:'button',class:'trial-action',onclick:()=>{notice.hidden=true;failures=0;load(progressOnly);}},'重新加载'));
      }
    }
  }
  queueMicrotask(load);
  return root;
}

export function runTable(rows,returnTo=''){
  const root=el('div',{class:'trial-history'});

  function historyRow(run){
    const preview=run.input_preview?.replace(/\s+/g,' ').trim();
    const status=el('td',{},
      el('span',{class:'catalog-status '+({success:'active',error:'trial-status-error'}[run.status]||'')},
        statusLabels[run.status]||run.status||'未知'));
    if(run.error_preview)status.append(el('div',{class:'trial-error-preview',title:run.error_preview},run.error_preview));
    return el('tr',{},
      el('td',{class:'trial-id-cell'},link(run.run_id,taskPath(run.agent_id,run.run_id,returnTo),'trial-run-id'),
        run.agent_name?el('span',{class:'trial-agent-name'},run.agent_name):null),
      el('td',{class:'trial-input-cell'},
        el('span',{class:'trial-input-preview',title:preview},preview||'—')),
      status,
      el('td',{},Number(run.revision)?'v'+run.revision:'草稿'),
      el('td',{},el('time',{datetime:run.started_at},new Date(run.started_at).toLocaleString('zh-CN',{hour12:false}))),
      el('td',{},duration(run.duration_ns)),
      el('td',{},tokenCounts(run.token_usage)),
      el('td',{},el('div',{class:'trial-row-actions'},
        link('查看详情',taskPath(run.agent_id,run.run_id,returnTo),'trial-action'),['queued','running','waiting','interrupted'].includes(run.status)?null:traceLink(run.agent_id,run.run_id,run.revision,true,returnTo))));
  }

  const body=el('tbody',{},...(rows.length?rows.map(historyRow)
    :[el('tr',{},el('td',{class:'empty',colspan:runColumns.length},'还没有符合条件的执行记录'))]));
  root.append(catalogTable('执行记录',runColumns,body));
  return root;
}
