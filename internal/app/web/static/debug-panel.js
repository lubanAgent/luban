import {el,button,area,field,option,text,link,notice,revisions} from './controls.js';
import {taskFields} from './trial-cases.js';
import {taskDetail,taskPath,duration,tokenCounts} from './run-table.js';
import {dialog,decide,diff,preview,openDraft} from './draft.js';

const scopes={single:'只跑此节点',suffix:'从此处跑到结束',prefix:'从头跑到此处',full:'完整运行'};
const nodeEntry=mode=>mode==='single'||mode==='suffix';
const partial=mode=>mode==='single'||mode==='prefix';
const complete=state=>!['queued','running','waiting'].includes(state);
const label=r=>Number(r)?'v'+r:'草稿';
const show=value=>el('pre',{class:'pre'},preview(value));
const entryPath=(path,id)=>path+'/runs/'+encodeURIComponent(id);
const checkpoint=cp=>({source:'checkpoint',run_id:cp.run_id,trace_run_id:cp.trace_run_id,node_uid:cp.node_uid,visit_no:cp.visit_no||1});
const config=d=>({source:'draft',draft_id:d.draft_id,lock_version:d.lock_version});
const material=value=>{
  const parts=value?.messages?.[0]?.content;
  return value?.messages?.length===1&&parts?.length===1&&parts[0].type==='text'?parts[0].text:value;
};

function nodeFields(value,cache){
  const raw=area(cache?.text??(typeof value==='string'?value:JSON.stringify(value,null,2)),4);
  raw.setAttribute('aria-label','节点输入');
  const asJSON=el('input',{type:'checkbox',checked:cache?.json??(value!==null&&typeof value==='object')});
  return {list:el('div',{},raw,el('label',{class:'muted'},asJSON,' JSON 输入')),
    capture:()=>({text:raw.value,json:asJSON.checked}),
    read:()=>asJSON.checked?JSON.parse(raw.value):raw.value};
}

function configureCase(api,base,draft,nodeUID,input,from,done,saved){
  const name=text(saved?.name),context=area(saved?.context,2),expected=area(saved?.expected,2),error=notice();
  expected.placeholder='精确匹配文本，或填写要检查的 JSON 字段';
  const shared=el('input',{type:'checkbox',checked:saved?.owner_id===0,disabled:!!saved});
  const fields=nodeUID?nodeFields(input):taskFields(draft.definition,input);
  const save=button('保存用例',async()=>{
    save.disabled=true;
    try{
      const row=await api(base+'/cases'+(saved?'/'+saved.id:''),saved?'PUT':'POST',{
        draft_id:draft.draft_id,lock_version:draft.lock_version,version:saved?.version,
        name:name.value,input:fields.read(),node_uid:nodeUID,source_run_id:from||'',expected:expected.value,context:context.value,shared:shared.checked});
      done(row);popup.close();
    }catch(err){error.textContent=err.message;save.disabled=false;}
  },'primary');
  const popup=dialog((saved?'编辑':'存为')+(nodeUID?'节点':'整单')+'用例',field('用例名称',name),
    fields.compatible===false?el('p',{class:'notice'},'当前草稿输入字段已变更，请按新结构核对后再保存。'):null,
    fields.list,field('背景说明',context),field('预期输出（可选）',expected),
    el('label',{},shared,' 共享给资源维护者（请先删除输入中的私密信息）'),
    error,el('div',{class:'actions'},save));
  name.focus();
}

export function debugPanel({session,designer,params,api,read,form,refresh}){
  const scope=el('select',{'aria-label':'运行范围'},...Object.entries(scopes).map(([id,title])=>option(id,title)));
  const inputs=el('div',{class:'dev-input'}),source=el('span',{class:'muted'});
  const picker=button('换输入',()=>safely(pickInput),'trial-action');
  const recent=button('使用最近输入',()=>safely(latest),'trial-action');
  const save=button('存为用例',()=>safely(saveCase),'trial-action');
  const history=button('调试记录',()=>safely(records),'trial-action');
  const batch=button('批量验证',()=>safely(()=>pickInput(true)),'trial-action');
  const error=notice(),hint=el('p',{class:'muted dev-plan'}),compare=el('div'),sessionView=el('div');
  const mock=area('',2);mock.placeholder='{"工具名":{"ok":true}}';
  const run=button('运行',()=>safely(()=>busy?stop():submit()),'primary run-debug');
  const rebuild=button('先跑到上一步并带入结果',()=>safely(prepare),'trial-action');
  const warning=el('p',{class:'dev-stale',role:'status'});
  const expand=button('展开',()=>{
    const wide=node.closest('.dev-workspace').classList.toggle('wide-debug');
    expand.textContent=wide?'收起':'展开';
  },'trial-action');
  const edits=el('div',{class:'actions'},save,batch,recent);
  const node=el('section',{class:'dev-debug','aria-label':'草稿调试'},
    el('header',{class:'toolbar'},el('h2',{},'调试'),el('div',{class:'actions'},history,expand)),
    scope,el('div',{class:'toolbar debug-source'},source,picker),inputs,edits,
    el('details',{class:'debug-mocks'},el('summary',{},'模拟外部操作'),field('按工具名填写模拟结果 JSON',mock)),
    hint,rebuild,error,run,warning,compare,sessionView);
  const slots=new Map();
  let trialSkill=params.has('skill')?{id:Number(params.get('skill')),draft_id:params.get('draft'),revision:0}:null;
  if(trialSkill){
    const heading=el('div',{class:'debug-override'},el('p',{},'本次将临时使用 Skill #'+trialSkill.id+' 的草稿。'),
      button('应用到 Agent 草稿',()=>safely(async()=>{
        designer.bindSkill(trialSkill.id,trialSkill,true);
        await session.flush();trialSkill=null;heading.remove();
      }),'trial-action'),
      button('取消联调',()=>{trialSkill=null;heading.remove();},'trial-action'));
    node.prepend(heading);
  }
  const path=()=>'/agents/'+session.item().id;
  let serial=0,busy=false,activeRuns=[],mode='full',slot,currentKey='',revision=0,validation=null,pendingRequest;
  function safely(fn){
    error.textContent='';
    Promise.resolve().then(fn).catch(err=>{error.textContent=err.message;});
  }
  function steps(){
    const flow=designer.flow();
    const target=designer.active(),i=flow.findIndex(s=>s.node_uid===target);
    const a=nodeEntry(mode)?i:0,b=partial(mode)?i:flow.length-1;
    return {flow,target,i,a,b,uid:nodeEntry(mode)?target:''};
  }
  const resultKey=()=>mode==='prefix'?mode+'/'+designer.active():mode;
  async function latest(){
    const {uid}=steps();
    const current=serial;
    const draft=await session.flush();
    const rows=await api('/agents/'+draft.id+(uid?'/debug/checkpoints?node_uid='+encodeURIComponent(uid):'/replay-runs'));
    if(current!==serial)return;
    if(!rows.length)throw Error('暂无可用的输入，可以手填或使用用例。');
    if(uid)await selectCheckpoint(rows[0]);
    else await selectRun(rows[0].run_id);
  }
  function tick(){
    const {flow,a,b,i}=steps();
    hint.textContent=flow.slice(a,b+1).map((s,j)=>s.name||('第 '+(a+j+1)+' 步')).join(' → ');
    rebuild.hidden=!nodeEntry(mode)||i<1;
    rebuild.disabled=busy;
    scope.hidden=flow.length===1&&!nodeEntry(mode);
    run.textContent=busy?(activeRuns.length?'停止运行':'正在提交…'):'运行 · '+scopes[mode];
    run.disabled=busy&&!activeRuns.length;
    batch.disabled=busy;
    const s=slot?.results[resultKey()];
    recent.hidden=!!slot?.ref||!!slot?.modified;
    warning.textContent=[s&&s.revision!==revision?'运行后配置已修改':'',s&&s.entry!==slot.value?'运行后输入已修改':'',
      slot?.modified?'已修改输入 · 不会覆盖原材料':'',slot?.warnings||''].filter(Boolean).join('。');
    for(const [j,pick] of [...form.querySelectorAll('.step-link')].entries()){
      let state=pick.querySelector('.step-state');
      if(!state){state=el('small',{class:'step-state'});pick.querySelector('.step-copy').append(state);}
      const matching=s?.checkpoints?.find(c=>c.node_uid===pick.dataset.uid);
      state.textContent=matching?({success:'已执行',error:'失败',stopped:'已停止',prepared:'已备好输入',skipped:'跳过'}[matching.node_state]||matching.node_state):
        j<a&&slot?.ref?.source==='checkpoint'?'使用历史输入':j<a||j>b||s?.finished?'未运行':s?'等待执行':'';
    }
  }
  function renderInput(){
    const {uid}=steps();
    const value=slot.value,visible=material(value);
    const editor=uid?nodeFields(visible,slot.raw):taskFields({input_schema:JSON.parse(slot.schema||'null')},visible);
    const local=slot;
    editor.list.oninput=()=>{
      local.raw=editor.capture?.();
      try{local.value=editor.read();local.invalid='';}
      catch{local.invalid='请输入合法的节点 JSON。';}
      serial++;local.modified=true;local.ref=null;
      tick();
    };
    inputs.replaceChildren(editor.list);
    source.textContent=local.source||'自定义输入';
    if(local.origin)inputs.append(button('恢复原输入',()=>setEntry(local.origin),'trial-action'));
    tick();
  }
  function setEntry(data){
    serial++;
    slot.raw=null;slot.value=data.value;slot.invalid='';slot.modified=false;
    slot.source=data.source;slot.ref=data.ref;slot.warnings=data.warnings||'';
    slot.origin=data.ref?data:null;
    if(data.baseline)slot.baseline=data.baseline;
    renderInput();renderResults();
  }
  async function selectCheckpoint(cp){
    const local=slot,epoch=serial;
    if(cp.replay_state!=='ready')throw Error('这次节点输入不可用。'+(cp.reason_code||'请尝试手填或重新生成上游输入。'));
    const rows=await api(entryPath(path(),cp.run_id)+'/checkpoints?'+new URLSearchParams({
      node_uid:cp.node_uid,trace_run_id:cp.trace_run_id,visit_no:cp.visit_no||1}));
    if(local!==slot||epoch!==serial)return;
    const row=rows.find(r=>r.trace_run_id===cp.trace_run_id&&r.node_uid===cp.node_uid&&r.visit_no===cp.visit_no);
    if(!row||row.input===undefined)throw Error('该节点没有可用的入口，请手动输入或从上游重建。');
    setEntry({value:row.input,source:'第 '+row.step_no+' 步 · '+row.run_id,ref:checkpoint(row),
      baseline:{id:row.run_id,output:row.output,mode:'single',input:row.input}});
  }
  async function selectRun(id){
    const local=slot,epoch=serial;
    const reply=await api(entryPath(path(),id)+'/result');
    if(local!==slot||epoch!==serial)return;
    if(nodeEntry(reply.scope))throw Error('这是一次局部执行，请在对应节点里读取输入。');
    let value=reply.input||'';
    if(read().input_schema?.type==='object'&&typeof value==='string')value=JSON.parse(value);
    setEntry({value,source:label(reply.run.revision)+' · '+id,ref:{source:'run',run_id:id},baseline:{id,output:reply.output,mode:reply.scope||'full',input:value}});
  }
  function change(){
    mode=scope.value;
    const {uid,flow,i}=steps();
    const key=uid||'full';
    let schema=uid?JSON.stringify([flow[i]?.type,flow[i]?.function_id,flow[i]?.func]):'';
    try{if(!uid)schema=JSON.stringify(read().input_schema);}catch{}
    if(currentKey!==key||slot?.schema!==schema){
      currentKey=key;
      slot=slots.get(key);
      if(!slot||slot.schema!==schema){
        const previous=uid?undefined:slot?.value;
        slot={schema,value:previous&&typeof previous==='object'?previous:'',results:{}};
        slots.set(key,slot);
      }
      renderInput();
    }
    serial++;
    error.textContent='';
    renderResults();tick();
  }
  function renderResults(){
    sessionView.replaceChildren();compare.replaceChildren();
    const base=slot.baseline,s=slot.results[resultKey()];
    if(base||s){
      const side=(title,content)=>el('div',{},el('small',{},title),show(content));
      const row=el('div',{class:'compare-grid'});
      if(base){
        row.append(side('基线 · '+base.id,base.output));
        if(base.mode!==mode||JSON.stringify(base.input)!==JSON.stringify(slot.value))compare.append(el('small',{},'范围或输入与基线不同'));
      }
      if(s)row.append(side('本次 · '+s.id,s.output??(s.finished?'没有输出':'等待结果…')));
      compare.append(row);
      if(s?.finished)compare.append(el('div',{class:'actions'},
        button('固定为基线',()=>{slot.baseline={id:s.id,mode,output:s.output,input:s.entry};renderResults();},'trial-action'),
        button('对比配置',()=>safely(()=>compareConfig(s.id,slot.baseline?.id)),'trial-action')));
    }
    if(s?.id)sessionView.append(taskDetail(session.item().id,s.id,api,location.hash,{inline:true,onResult:reply=>update(s,reply)}));
  }
  async function update(s,reply){
    if(s.finished||!complete(reply.run.status))return;
    s.finished=true;s.output=reply.error||reply.output;
    if(s.isDraft&&s.mode==='full')validation=reply.run.status==='success'?{revision:s.revision,simulated:reply.simulated}:null;
    if(activeRuns.includes(s.id)){activeRuns=[];busy=false;}
    try{s.checkpoints=await api(entryPath(path(),s.id)+'/checkpoints');}catch{}
    if(!node.isConnected)return;
    if(s.prepare&&reply.run.status==='success'&&s.prepare===designer.active()&&s.submitted===serial){
      const cp=s.checkpoints?.find(c=>c.node_uid===s.prepare);
      if(cp)safely(()=>selectCheckpoint(cp));
    }
    if(slot.results[resultKey()]===s&&s.finished&&compare.querySelector('.compare-grid'))renderResults();
    tick();
  }
  async function stop(){
    await Promise.all(activeRuns.map(id=>api(entryPath(path(),id)+'/stop','POST',{})));
    tick();
  }
  async function submit({caseIDs,caseNames,prior,prepare,configRef}={}){
    if(busy)return;
    const {target,flow,i}=steps();
    if(!target)throw Error('请选择执行节点');
    if(slot.invalid&&!caseIDs)throw Error(slot.invalid);
    const chosen=slot,originalInput=slot.value,requested=mode,key=serial,captured=revision,recordKey=resultKey();
    const bundle={scope:prepare?'prefix':requested,node_uid:prepare?flow[i-1].node_uid:target,
      prepare_entry_for:prepare,mocks:mock.value.trim()?JSON.parse(mock.value):undefined,
      skill_override:configRef?undefined:trialSkill||undefined};
    if(caseIDs)bundle.case_ids=caseIDs;
    else if(prepare)bundle.input=slots.get('full')?.ref||{source:'custom',value:slots.get('full')?.value};
    else bundle.input=chosen.ref||{source:'custom',value:chosen.value};
    busy=true;tick();
    try{
      const draft=await session.flush();
      if(captured!==revision)throw Error('配置刚刚变化，请重新运行。');
      bundle.config=configRef||config(draft);
      const signature=JSON.stringify(bundle);
      if(pendingRequest?.signature!==signature)pendingRequest={signature,request_id:crypto.randomUUID()};
      bundle.request_id=pendingRequest.request_id;
      const plan=await api(path()+'/debug/plan','POST',bundle);
      chosen.warnings=(plan.warnings||[]).join('。');
      if(key!==serial||captured!==revision)throw Error('执行范围或配置已变动，请重新运行。');
      const reply=await api(path()+'/debug/tasks','POST',{...bundle,plan_token:plan.plan_token});
      pendingRequest=null;
      activeRuns=reply.run_ids?.length?reply.run_ids:[reply.run_id];
      if(caseIDs){batchResults(caseIDs,caseNames,activeRuns,captured,configRef,prior);return;}
      const s={id:activeRuns[0],submitted:key,isDraft:!bundle.skill_override&&!configRef,mode:requested,revision:captured,entry:originalInput,prepare};
      chosen.results[recordKey]=s;
      if(chosen===slot&&requested===mode)renderResults();
      await monitor(s);
    }catch(err){activeRuns=[];busy=false;throw err;}
    finally{tick();}
  }
  async function monitor(s){
    // Keep counting the original run if the user switches to a different input.
    tick();
    while(node.isConnected&&!s.finished){
      await new Promise(resolve=>setTimeout(resolve,1200));
      if(!node.isConnected||s.finished)return;
      if(slot.results[resultKey()]!==s)await update(s,await api(entryPath(path(),s.id)+'/result'));
    }
  }
  async function prepare(){
    if(!slots.get('full')?.value&&!slots.get('full')?.ref){
      const editor=taskFields({input_schema:read().input_schema});
      if(!await decide('准备上游输入',editor.list,'运行上游'))return;
      slots.set('full',{value:editor.read(),schema:JSON.stringify(read().input_schema),results:{}});
    }else if(!await decide('重新生成节点输入','将按当前草稿运行前面的步骤，完成后带入新的节点输入。','运行上游'))return;
    await submit({prepare:designer.active()});
  }
  async function saveCase(){
    const draft=await session.flush();
    if(slot.invalid)throw Error(slot.invalid);
    configureCase(api,path(),draft,steps().uid,slot.value,slot.ref?.run_id,row=>{source.textContent='已保存用例 · '+row.name;});
  }
  async function compareConfig(id,other){
    await session.flush();
    const snap=await api(entryPath(path(),id)+'/snapshot');
    const next=other?await api(entryPath(path(),other)+'/snapshot'):null;
    const view=next?next.definition:session.item().definition;
    const comparison=diff(snap.definition,view,['本次运行配置',next?'基线配置':'草稿配置']);
    const problem=notice();
    if(next){
      const [current,base]=await Promise.all([id,other].map(run=>api(entryPath(path(),run)+'/result')));
      const metrics=(reply,snapshot)=>el('section',{},
        el('strong',{},(scopes[snapshot.scope]||'完整运行')+' · '+label(snapshot.revision)),
        el('p',{},duration(reply.run.duration_ns)+(reply.simulated?' · 含模拟':'')),
        tokenCounts(reply.run.token_usage),show(reply.error||reply.output));
      const changed=snap.case_id&&snap.case_id===next.case_id&&snap.case_version!==next.case_version;
      comparison.prepend(el('h3',{},'运行对比'),
        el('div',{class:'compare-grid'},metrics(current,snap),metrics(base,next)),
        el('p',{class:'notice'},[changed?'同一用例的内容已变化':'',
          snap.scope!==next.scope?'执行范围不同':'',snap.config_hash!==next.config_hash?'配置或依赖不同':'',
          current.input!==base.input?'输入不同':''].filter(Boolean).join(' · ')),
        el('details',{},el('summary',{},'完整输入'),el('div',{class:'compare-grid'},show(current.input),show(base.input))),
        el('h3',{},'配置差异'));
    }
    if(snap.skills?.length||next?.skills?.length){
      const section=el('details',{class:'disclosure'},el('summary',{},'Skill 正文与附件'));
      if(next)section.append(diff(snap.skills,next.skills,['本次','基线']));
      else for(const sk of snap.skills)section.append(el('strong',{},sk.name),show(sk.instructions),
        ...(sk.files||[]).map(f=>el('p',{},f.path+' · '+f.size+' B')));
      comparison.append(section);
    }
    const popup=dialog('运行时配置',comparison,problem,el('div',{class:'actions'}));
    async function restore(single){
      const d=await session.flush();
      const body=structuredClone(snap.definition);
      if(single){
        const uid=designer.active(),step=body.flow?.find(n=>n.node_uid===uid);
        if(!step)throw Error('历史配置中未找到相同节点');
        Object.assign(body,structuredClone(d.definition),{flow:d.definition.flow.map(n=>n.node_uid===uid?structuredClone(step):structuredClone(n))});
      }
      const changes=diff(d.definition,body,['当前草稿','恢复后']);
      const recoveries=[];
      const endpoint=entryPath(path(),id)+'/restore-skill';
      for(const sk of snap.skills||[]){
        if(!sk.draft_id)continue;
        const selected=body.flow.filter(n=>!single||n.node_uid===designer.active());
        if(!selected.some(n=>n.skills?.some(b=>b.id===sk.id&&b.draft_id)))continue;
        const plan=await api(endpoint,'POST',{skill_id:sk.id});
        if(!plan.revision&&plan.draft_id===sk.draft_id&&plan.lock_version===sk.lock_version)continue;
        recoveries.push(plan);
        changes.append(el('p',{},sk.name+(plan.revision?' 将固定到已有版本 v'+plan.revision:' 将恢复为 Skill 草稿，使用该草稿的其他 Agent 也会看到修改。')),
          el('details',{},el('summary',{},'查看将要恢复的 Skill 内容'),show(plan.source),
            ...(plan.attachments||[]).map(f=>el('p',{},f.path+' · '+f.size+' B'))));
      }
      if(recoveries.some(r=>!r.revision))changes.append(el('p',{class:'notice'},'Skill 将逐个恢复。若后续操作冲突，已恢复的 Skill 草稿会保留，请重新核对。'));
      if(!await decide('将历史配置恢复到草稿',changes,'确认恢复'))return;
      if(session.dirty()||session.item().lock_version!==d.lock_version)throw Error('草稿已修改，请重新核对');
      for(const plan of recoveries){
        const next=plan.revision?{id:plan.id,revision:plan.revision}:
          {id:plan.id,revision:0,draft_id:(await api(endpoint,'POST',{skill_id:plan.id,plan_token:plan.plan_token})).draft_id};
        for(const n of body.flow)if(n.skills)n.skills=n.skills.map(b=>b.id===plan.id?next:b);
      }
      await api(path()+'/draft','PUT',{...body,draft_id:d.draft_id,lock_version:d.lock_version});
      popup.close();await refresh();
    }
    const recover=single=>async()=>{
      for(const b of popup.lastElementChild.children)b.disabled=true;
      try{problem.textContent='';await restore(single);}
      catch(err){problem.textContent=err.message;}
      finally{for(const b of popup.lastElementChild.children)b.disabled=false;}
    };
    popup.lastElementChild.append(button('恢复当前节点',recover(true)),button('恢复整个配置',recover(false)));
  }
  async function records(){
    await session.flush();
    const rows=await api(path()+'/runs?channel=debug');
    const list=el('div');
    const popup=dialog('调试记录',list);
    for(const row of rows){
      const id=row.run_id;
      list.append(el('div',{class:'card'},el('strong',{},(scopes[row.scope]||'完整运行')+' · '+row.status),
        el('small',{},'　'+new Date(row.started_at).toLocaleString()+' · '+duration(row.duration_ns)),
        el('p',{},row.input_preview||id),tokenCounts(row.token_usage),
        el('div',{class:'actions'},link('查看详情',taskPath(session.item().id,id,location.hash),'trial-action'),
          button('对比并恢复',()=>{popup.close();safely(()=>compareConfig(id));},'trial-action'),
          button('用此配置试跑',()=>{popup.close();safely(()=>submit({configRef:{source:'snapshot',run_id:id}}));},'trial-action'))));
    }
    if(!rows.length)list.textContent='暂无调试记录';
    list.addEventListener('click',e=>{if(e.target.closest('a'))popup.close();});
  }

  async function pickInput(multi=false){
    const draft=await session.flush();
    const {uid}=steps();
    const list=el('section',{class:'case-library'}),problem=notice();
    const popup=dialog(multi?'批量验证':'选择输入',problem,list);
    const action=(label,fn,css='trial-action')=>button(label,async()=>{
      try{problem.textContent='';await fn();}catch(err){problem.textContent=err.message;}
    },css);
    async function pick(cp){
      await selectCheckpoint(cp);
      popup.close();
    }
    if(!multi){
      const id=text();id.placeholder='输入或粘贴 Run ID';
      const runChoices=el('div');
      const load=action('查找',async()=>{
        if(!id.value.trim())throw Error('请选择一次运行');
        if(!uid){await selectRun(id.value.trim());popup.close();return;}
        const candidates=await api(entryPath(path(),id.value.trim())+'/checkpoints');
        runChoices.replaceChildren();
        for(const cp of candidates.filter(c=>c.node_uid===uid)){
          runChoices.append(action('第 '+cp.step_no+' 步 · '+cp.trace_run_id+' · '+(cp.reason_code||cp.replay_state),()=>pick(cp)));
        }
        if(!runChoices.childElementCount)runChoices.textContent='该记录没有对应节点的入口，可重新生成上游输入。';
      });
      list.append(action('自定义输入',()=>{setEntry({value:''});popup.close();inputs.querySelector('textarea')?.focus();}),
        el('div',{class:'toolbar run-picker'},id,load),runChoices,el('h3',{},'最近可用输入'));
      try{
        const recent=await api(path()+(uid?'/debug/checkpoints?node_uid='+encodeURIComponent(uid):'/replay-runs'));
        for(const row of recent.slice(0,5))list.append(action(row.run_id+' · '+(row.trace_run_id||row.input_preview||label(row.revision)),
          async()=>{if(uid)await pick(row);else{await selectRun(row.run_id);popup.close();}}));
        if(!recent.length)list.append(el('small',{},'未找到对应的历史输入'));
      }catch(err){problem.textContent=err.message;}
    }
    list.append(el('h3',{},uid?'节点用例':'整单用例'));
    const choices=[];
    const cases=await api(path()+'/cases?node_uid='+encodeURIComponent(uid));
    for(const row of cases){
      const name=row.name+(row.owner_id===0?' · 共享':' · 个人');
      if(multi){
        const check=el('input',{type:'checkbox',value:row.id,checked:true});
        choices.push(check);
        list.append(el('label',{class:'choice'},check,name));
      }else{
        const pickCase=action(name,async()=>{
          const saved=await api(path()+'/cases/'+row.id);
          setEntry({value:saved.input,source:'用例 · '+name,ref:{source:'case',case_id:row.id}});
          popup.close();
        });
        const edit=action('编辑',async()=>{
          const saved=await api(path()+'/cases/'+row.id);
          configureCase(api,path(),draft,uid,saved.input,saved.source_run_id,()=>{
            popup.close();safely(pickInput);
          },saved);
        });
        const remove=action('删除',async()=>{
          if(!await decide('删除用例',row.name,'确认删除'))return;
          await api(path()+'/cases/'+row.id,'DELETE',{version:row.version});
          pickCase.parentNode.remove();
        });
        list.append(el('div',{class:'toolbar'},pickCase,el('div',{class:'actions'},edit,remove)));
      }
    }
    if(!cases.length)list.append(el('small',{},'暂无对应的用例。可先从输入区保存。'));
    if(multi&&choices.length){
      const count=el('p',{class:'muted'});
      const chosenIDs=()=>choices.filter(c=>c.checked).map(c=>c.value);
      const estimate=()=>{
        const {flow,a,b}=steps(),n=chosenIDs().length;
        count.textContent=n+' 份用例 · 预计 '+n*flow.slice(a,b+1).filter(s=>s.type==='model').length+
          ' 次模型调用（不含循环与重试）。批量验证禁用真实外部写入。';
      };
      list.onchange=estimate;estimate();
      list.append(count,
        action('运行选中用例',()=>{
          const caseIDs=chosenIDs();
          if(!caseIDs.length)throw Error('请至少选择一个用例');
          const caseNames=new Map(cases.map(c=>[c.id,c.name]));
          popup.close();safely(()=>submit({caseIDs,caseNames}));
        },'primary'));
    }
  }
  function batchResults(ids,caseNames,runs,captured,configRef,prior){
    const list=el('div'),summary=el('p'),problem=notice();
    const popup=dialog('批量验证',summary,problem,list);
    const target=designer.active(),inputMode=mode;
    const rows=runs.map((id,index)=>{
      const caseID=ids[index];
      const detail=link('查看详情',taskPath(session.item().id,id,location.hash),'trial-action');
      detail.onclick=()=>popup.close();
      const line=el('div',{class:'card'},detail);
      list.append(line);
      return {id,line,detail,caseID};
    });
    const stopBatch=button('停止未完成项',async()=>{
      try{await stop();}catch(err){problem.textContent=err.message;}
    });
    popup.append(stopBatch);
    function rerun(caseIDs,configRef,prior){
      if(designer.active()!==target||mode!==inputMode){
        problem.textContent='范围已变化，请重新选择用例。';return;
      }
      popup.close();safely(()=>submit({caseIDs,caseNames,configRef,prior}));
    }
    function render(entry,result){
      entry.result=result;
      entry.done=complete(result.run.status);
      entry.failed=entry.done&&(result.run.status!=='success'||result.check==='不通过');
      const ref=prior?.get(entry.caseID);
      const summary=el('p',{},result.run.status+' · '+
        (result.check?preview(result.check):entry.done?'待人工判断':'执行中')+(result.simulated?' · 含模拟':''));
      const side=(title,r)=>el('div',{},el('small',{},title+' · '+duration(r.run.duration_ns)),show(r.error||r.output));
      const output=ref?el('div',{class:'compare-grid'},side('上次',ref.result),side('本次',result)):show(result.error||result.output);
      const view=button('对比两次运行',async()=>{
        try{await compareConfig(entry.id,ref.id);}catch(err){problem.textContent=err.message;}
      },'trial-action');
      entry.line.replaceChildren(el('strong',{},caseNames.get(entry.caseID)+' · '+label(result.run.revision)),
        el('small',{},entry.id),summary,output,el('div',{class:'actions'},entry.detail,ref&&entry.done?view:null));
      if(ref&&entry.done&&(ref.result.case_version!==result.case_version||ref.result.input!==result.input))entry.line.append(el('small',{class:'notice'},'用例版本或输入已变化，结果不可直接比较。'));
    }
    async function poll(){
      if(!node.isConnected)return;
      try{
        for(const entry of rows.filter(x=>!x.done)){
          const result=await api(entryPath(path(),entry.id)+'/result');
          render(entry,result);
        }
        problem.textContent='';
      }catch(err){
        problem.textContent='刷新失败，将继续重试。'+err.message;
        if(!popup.open)error.textContent=problem.textContent;
        setTimeout(poll,3000);return;
      }
      activeRuns=rows.filter(x=>!x.done).map(x=>x.id);
      summary.textContent='已完成 '+(runs.length-activeRuns.length)+' / '+runs.length+(revision!==captured?' · 草稿已修改':'');
      if(activeRuns.length){setTimeout(poll,1200);return;}
      busy=false;tick();stopBatch.remove();
      const previous=new Map(rows.map(row=>[row.caseID,row]));
      const failed=rows.filter(r=>r.failed).map(row=>row.caseID);
      if(failed.length)popup.append(button('重试失败项',()=>rerun(failed,configRef,previous)));
      const head=session.item().head_no;
      if(head){
        const selected=el('select',{},option('','当前草稿'),...revisions(head));
        popup.append(el('div',{class:'toolbar'},field('选择对照配置',selected),
          button('用相同用例重新运行 '+ids.length+' 项',()=>{
            const revision=Number(selected.value);
            rerun(ids,revision?{source:'revision',revision}:undefined,previous);
          })));
      }
    }
    poll();
  }

  scope.value=params.get('node')?'single':'full';
  scope.onchange=change;
  form.addEventListener('draftchange',()=>{revision++;tick();});
  designer.node.addEventListener('selectnode',()=>{
    safely(()=>{if(session.dirty())session.flush().catch(()=>{});change();});
  });
  form.addEventListener('change',event=>{
    if(event.target.closest('.agent-input-card,.function-binding'))safely(change);
  });
  function shortcut(event){
    if((event.metaKey||event.ctrlKey)&&event.key==='Enter'&&!event.isComposing){
      event.preventDefault();if(!busy)run.click();
    }
  }
  form.addEventListener('keydown',shortcut);
  node.addEventListener('keydown',shortcut);
  if(params.get('node')&&!designer.select(params.get('node')))scope.value='full';
  change();
  if(params.get('run'))safely(async()=>{
    if(params.get('node')){
      if(designer.active()!==params.get('node'))throw Error('当前草稿没有对应节点，请从历史配置核对。');
      await selectCheckpoint({run_id:params.get('run'),node_uid:params.get('node'),trace_run_id:params.get('trace'),
        visit_no:Number(params.get('visit')||1),replay_state:'ready'});
    }else await selectRun(params.get('run'));
  });
  return {node,review:()=>validation?.revision!==revision?'当前配置尚未完整验证。':validation.simulated?'完整验证含模拟操作。':'最近一次完整运行成功。'};
}

export async function trySkill(api,skill){
  const models=await api('/models');
  const model=el('select',{'aria-label':'模型'},...models.map(m=>option(m.name,m.name)));
  const gateway=text(),secret=el('input',{type:'password',autocomplete:'new-password'}),input=area('',4);
  const error=notice(),result=el('div'),base='/skills/'+skill.id;
  const start=button('试用当前草稿',async()=>{
    start.disabled=true;
    try{
      const reply=await api(base+'/debug/tasks','POST',{draft_id:skill.draft_id,lock_version:skill.lock_version,
        modelName:model.value,baseUrl:gateway.value.trim(),modelKey:secret.value,input:input.value});
      secret.value='';
      result.replaceChildren(taskDetail(skill.id,reply.run_id,api,location.hash,{inline:true,skill:true}));
    }catch(err){error.textContent=err.message;}finally{start.disabled=false;}
  },'primary');
  const popup=dialog('试用 Skill',field('模型',model),field('网关地址',gateway),field('API Key',secret),
    field('任务输入',input),start,error,result);
  const agents=await api('/agents?view=management');
  if(!agents.length)return;
  const selected=el('select',{'aria-label':'Agent'},option('','选择 Agent'),...agents.map(item=>option(item.id,item.name)));
  const steps=el('select',{'aria-label':'模型节点'});
  selected.onchange=async()=>{
    steps.replaceChildren();
    if(!selected.value)return;
    try{
      const draft=await openDraft(api,'agents',selected.value);
      for(const step of draft.definition.flow||[])if(step.type==='model'){
        steps.append(option(step.node_uid,step.name));
      }
    }catch(err){error.textContent=err.message;}
  };
  const linkAgent=button('进入节点联调',()=>{
    if(!steps.value)return;
    popup.close();
    location.hash='/agents/'+selected.value+'/edit?'+new URLSearchParams({node:steps.value,skill:skill.id,draft:skill.draft_id});
  });
  popup.append(el('details',{class:'disclosure'},el('summary',{},'在 Agent 中试用'),field('Agent',selected),field('模型节点',steps),linkAgent));
}
