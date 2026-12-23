import {el,button,notice,field,area,option} from './controls.js';

export function dialog(label,...nodes){
  const close=button('关闭',()=>root.close(),'trial-action');
  const root=el('dialog',{class:'dev-dialog','aria-label':label},
    el('header',{class:'toolbar'},el('h2',{},label),close),...nodes);
  root.onclose=()=>root.remove();
  document.body.append(root);
  root.showModal();
  return root;
}

export function decide(title,description,label='确定'){
  return new Promise(resolve=>{
    let accepted=false;
    const root=dialog(title,typeof description==='string'?el('p',{},description):description,
      el('div',{class:'actions'},button('取消',()=>root.close()),
        button(label,()=>{accepted=true;root.close();},'primary')));
    root.addEventListener('close',()=>resolve(accepted));
  });
}

const eq=(a,b)=>JSON.stringify(a)===JSON.stringify(b);
const labels={name:'名称',description:'描述',flow:'执行节点',skills:'Skill',tools:'工具',files:'附件',systemPrompt:'提示词',
  modelName:'模型',input_schema:'输入格式',instructions:'Skill 正文',temperature:'温度',baseUrl:'模型网关',reasoningEffort:'思考程度',
  mcp_connections:'MCP',maxLoopCount:'循环次数',node_uid:'节点 ID',function_id:'函数',key:'资源标识',revision:'版本'};
const sensitive=new Set(['apiKey','modelKey','modelKeyCipher']);
const object=v=>v && typeof v==='object' && !Array.isArray(v);
export function preview(value){
  if(value===undefined)return '未设置';
  if(typeof value==='string')return value;
  return JSON.stringify(value,function(k,v){return sensitive.has(k)||(k==='content'&&this.path)?'已隐藏':v;},2);
}

function lines(left,right,visit,key=''){
  if(eq(left,right))return;
  if(object(left)&&object(right)){
    for(const name of new Set([...Object.keys(left),...Object.keys(right)])){
      if(!sensitive.has(name)&&!(name==='content'&&(left.path||right.path)))lines(left[name],right[name],visit,[key,labels[name]||name].filter(Boolean).join(' / '));
    }
  }else if(Array.isArray(left)&&Array.isArray(right)&&[...left,...right].every(v=>v?.node_uid||v?.path)){
    const id=o=>o.node_uid||o.path;
    const old=left.map(id),current=right.map(id);
    if(left[0]?.node_uid&&!eq(old,current))visit('步骤顺序',left.map(v=>v.name),right.map(v=>v.name));
    for(const uid of new Set([...old,...current])){
      const a=left[old.indexOf(uid)],b=right[current.indexOf(uid)];
      lines(a,b,visit,key+' / '+(b?.name||a?.name||uid));
    }
  }else visit(key||'内容',left,right);
}

export function diff(left,right,labels=['基线','当前']){
  const root=el('section',{class:'dev-diff'});
  lines(left,right,(key,a,b)=>{
    const block=el('div',{},el('strong',{},key),
      el('div',{class:'compare-grid'},...[a,b].map((v,i)=>el('div',{},el('small',{},labels[i]),el('pre',{class:'pre'},preview(v))))));
    root.append(block);
  });
  if(!root.childElementCount)root.append(el('p',{class:'muted'},'可见配置相同'));
  return root;
}

// Merge disjoint properties. Never silently combine concurrent edits to order or attachments.
function merge(base,local,remote,choices,key=''){
  if(eq(local,base))return remote;
  if(eq(remote,base)||eq(local,remote))return local;
  if([base,local,remote].every(object)){
    const value=Object.create(null);
    for(const k of new Set([...Object.keys(base),...Object.keys(local),...Object.keys(remote)])){
      value[k]=merge(base[k],local[k],remote[k],choices,[key,labels[k]||k].filter(Boolean).join(' / '));
    }
    return value;
  }
  if([base,local,remote].every(Array.isArray)&&base.every(n=>n.node_uid)&&
     [local,remote].every(arr=>eq(arr.map(n=>n.node_uid),base.map(n=>n.node_uid)))){
    return base.map((n,i)=>merge(n,local[i],remote[i],choices,key+' / 第 '+(i+1)+' 步 '+n.name));
  }
  if(!choices.has(key))choices.set(key,el('select',{},option('','请决定如何合并'),option('local','保留我的修改'),option('remote','使用服务器内容')));
  return choices.get(key).value==='local'?local:remote;
}

export async function openDraft(api,kind,id,base=0,fromRun=false){
  const path='/'+kind+'/'+id+'/draft';
  let current;
  try{current=await api(path);}
  catch(err){if(err.status!==404)throw err;}
  if(!current){
    try{return await api(path,'POST',{base});}
    catch(err){if(err.status!==409)throw err;current=await api(path);}
  }
  if(!fromRun&&base&&base!==current.base_revision){
    const version=await api('/'+kind+'/'+id+'/revisions/'+base);
    const note=el('div',{},el('p',{},'已有草稿。若要替换，请先保存现有草稿为版本，或明确放弃。'),
      diff(current.definition,version.definition,['当前草稿','v'+base]));
    await decide('将继续已有草稿',note,'继续编辑');
  }
  return current;
}

export function guardEdits(){
  let active;
  const dirty=()=>active?.dirty();
  window.addEventListener('beforeunload',event=>{
    if(dirty()){event.preventDefault();event.returnValue='';}
  });
  return {
    track(ctx){active=ctx;},
    async release(){
      if(!active)return true;
      const current=active;
      if(dirty()){
        try{await current.flush();}
        catch{
          if(!await decide('有修改尚未同步','离开会丢失当前页未保存的内容。','仍然离开'))return false;
        }
      }
      if(current===active){current.dispose();active=null;}
      return true;
    }
  };
}

// One save in flight. A response only acknowledges the edit sequence sent with that request.
export function draftSession({api,kind,item,form,read,validate,afterSave,afterPublish,afterDiscard,review,refresh,embedded=false}){
  const status=el('span',{class:'draft-status','aria-live':'polite'});
  const title=el('strong',{class:'badge'});
  const error=notice();
  const retry=button('重试保存',()=>flush().catch(()=>{}),'trial-action');
  const resolve=button('处理冲突',()=>reconcile().catch(report),'trial-action');
  const discard=button('放弃草稿',discardDraft,'trial-action');
  const publish=button('保存为版本',publishDraft,'primary');
  const execution=item?.execution_revision;
  const common=el('div',{class:'actions draft-actions'},title,status,
    kind==='agents'&&item?.head_no?el('span',{class:'muted'},'最新 v'+item.head_no+' · '+(execution?'执行 v'+execution:'未设置执行版本')):null,retry,resolve,...(embedded?[]:[discard,publish]));
  let seq=0,saved=0,pending,timer,conflict=false,disposed=false,busy=false,baseDraft=item;
  const base=()=>'/'+kind+'/'+item.id;
  const stamp=()=>({draft_id:item.draft_id,lock_version:item.lock_version});
  function report(err){
    conflict=err.status===409;
    error.textContent=err.message;
    resolve.hidden=!conflict||!item;
    retry.hidden=!resolve.hidden;
    status.textContent=conflict?'版本冲突':'修改未同步';
  }
  function acknowledge(){
    error.textContent='';
    retry.hidden=resolve.hidden=true;
    discard.hidden=!item;
    title.textContent=item?.base_revision?'草稿 · 基于 v'+item.base_revision:'新草稿';
    status.textContent=seq!==saved?'修改待同步':item?'已保存 '+new Date(item.updated_at||Date.now()).toLocaleTimeString():'填写名称后自动保存';
  }
  function changed(){
    if(disposed)return;
    seq++;clearTimeout(timer);
    form.dispatchEvent(new CustomEvent('draftchange'));
    if(conflict)return;
    status.textContent='修改待同步';
    timer=setTimeout(()=>flush().catch(()=>{}),800);
  }
  const dirty=()=>!disposed&&(saved!==seq||!!pending);
  async function drain(){
    while(!disposed&&(!item||saved!==seq)){
      const sent=seq;
      const data=await read();
      if(disposed)return;
      if(!item&&!data.name.trim())throw Error('请先填写名称，当前修改暂存在本页。');
      status.textContent='正在保存…';
      const creating=!item;
      item=item?await api(base()+'/draft','PUT',{...data,...stamp()}):await api('/'+kind+'/drafts','POST',data);
      saved=sent;
      baseDraft=item;
      if(!disposed){
        if(creating&&!embedded&&location.hash==='#/'+kind+'/new')history.replaceState(history.state,'','#'+base()+'/edit');
        afterSave?.(item,data,creating,sent===seq);
        acknowledge();
      }
    }
    return item;
  }
  function flush(){
    clearTimeout(timer);
    if(conflict)return Promise.reject(Error('请先处理草稿冲突'));
    if(!pending)pending=drain().catch(err=>{report(err);throw err;}).finally(()=>{pending=null;});
    return pending;
  }
  async function reconcile(){
    const origin=seq;
    let remote;
    try{remote=await api(base()+'/draft');}
    catch(err){
      if(err.status!==404)throw err;
      if(!await decide('原草稿已保存或放弃','从当前版本重新建立草稿，并核对本页未同步的改动。','重新建稿'))return;
      remote=await api(base()+'/draft','POST',{base:0});
    }
    const data=await read();
    const {apiKey,...local}=data;
    const keys=Object.keys(local);
    const pick=d=>Object.fromEntries(keys.map(k=>[k,d[k]]));
    const remoteData=pick(remote.definition),baseData=pick(baseDraft.definition);
    if(kind==='skills'){
      const paths=d=>(d.attachments||[]).map(f=>({path:f.path}));
      baseData.files=paths(baseDraft);
      remoteData.files=paths(remote);
      if(!eq(remote.attachments,baseDraft.attachments)&&!eq(local.files,baseData.files)){
        throw Object.assign(Error('附件也有并发修改，请先在本页复制要保留的文件内容，再刷新核对。'),{status:409});
      }
    }
    const choices=new Map();
    merge(baseData,local,remoteData,choices);
    const confirm=await decide('核对并发修改',el('div',{},el('p',{},'不同字段的修改将自动合并。相同字段请选择保留哪一侧。'),
      diff(remoteData,local,['服务器','我的修改']),...[...choices].map(([key,input])=>field(key,input))),'应用合并');
    if(!confirm)return;
    if(seq!==origin||[...choices.values()].some(c=>!c.value))throw Object.assign(Error('请重新核对并完成所有冲突选择。'),{status:409});
    const dataToSave=merge(baseData,local,remoteData,choices);
    if(apiKey&&dataToSave.baseUrl!==local.baseUrl)throw Object.assign(Error('网关不同，不能自动合并 API Key。请核对地址后重新输入。'),{status:409});
    await api(base()+'/draft','PUT',{...dataToSave,apiKey,draft_id:remote.draft_id,lock_version:remote.lock_version});
    saved=origin;conflict=false;refresh();
  }
  async function discardDraft(){
    if(!item||busy)return;
    busy=true;
    try{
      const old=item.base_revision?await api(base()+'/revisions/'+item.base_revision):null;
      const review=el('section',{},el('p',{},item.head_no?'所有未形成版本的修改都将丢弃。已保存版本不受影响。':'尚无正式版本。放弃后也将移除此资源。'),
        old?diff(old.definition,item.definition,['基线版本','将放弃的草稿']):null,
        kind==='skills'?el('p',{},'如有 Agent 使用此草稿，需要先解除绑定。'):null);
      if(!await decide('放弃草稿',review,'确认放弃'))return;
      clearTimeout(timer);
      if(pending)await pending;
      await api(base()+'/draft','DELETE',stamp());
      saved=seq;dispose();afterDiscard(item);
    }catch(err){report(err);}finally{busy=false;}
  }
  async function publishDraft(){
    if(busy)return;
    busy=publish.disabled=true;
    try{
      validate?.();
      const draft=await flush(),origin=seq;
      const request=stamp();
      const plan=await api(base()+'/version-preview','POST',request);
      const previous=plan.base_revision?await api(base()+'/revisions/'+plan.base_revision):null;
      const note=area('',2);note.maxLength=512;
      const summary=el('section',{},el('p',{},plan.unchanged?'内容与已有版本相同，保留草稿。':'执行版本保持不变。'+(review?.()||'')),
        ...(plan.skills||[]).map(skill=>el('p',{class:'badge'},(skill.unchanged?'复用 ':'同时保存 ')+skill.name+' v'+skill.revision)),
        previous?diff(previous.definition,draft.definition):el('small',{},'首次保存正式版本'),
        kind==='skills'?diff(previous?.attachments||[],draft.attachments||[],['原附件','当前附件']):null,
        !plan.unchanged?field('版本说明（可选）',note):null);
      if(!await decide((plan.unchanged?'查看已有版本 v':'保存为 v')+plan.revision,summary,plan.unchanged?'打开已有版本':'确认保存'))return;
      if(origin!==seq)throw Error('确认期间又有编辑，请重新核对。');
      const publishBody={...request,plan_token:plan.plan_token,change_note:note.value};
      const commit=()=>api(base()+'/version-commits','POST',publishBody);
      form.inert=true;
      let result={id:item.id,revision:plan.revision};
      try{
        if(!plan.unchanged)result=await commit();
      }catch(err){
        if(err.status&&err.status<500)throw err;
        if(!await decide('还未收到保存结果','可以按原请求找回提交结果，不会重复创建版本。','重试原请求'))throw err;
        result=await commit();
      }finally{form.inert=false;}
      dispose();afterPublish(result);
    }catch(err){error.textContent=err.message;}
    finally{busy=publish.disabled=false;}
  }
  function dispose(){disposed=true;clearTimeout(timer);}
  function keydown(event){
    if(!event.isComposing&&(event.metaKey||event.ctrlKey)&&event.key.toLowerCase()==='s'){
      event.preventDefault();flush().catch(()=>{});
    }
  }
  form.addEventListener('keydown',keydown);
  for(const type of ['input','change'])form.addEventListener(type,event=>{
    const exclude=event.target.closest('dialog,.import-review,.sf-path-action,[type=search],[type=file]');
    if(!exclude||!form.contains(exclude))changed();
  });
  form.onsubmit=event=>{event.preventDefault();if(!embedded)publishDraft();};
  acknowledge();
  return {common,error,dirty,dispose,flush,changed,item:()=>item,stamp};
}
