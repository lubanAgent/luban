import {el,field,link,option} from './controls.js';
import {casePanel,taskFields} from './trial-cases.js';
import {taskDetail} from './run-table.js';

export function trialPanel(item,api,{editable,versions,debugRun,useCases}){
  const path='/agents/'+item.id;
  const metadata=new Map([[String(item.revision),item]]);
  const inputsByRevision=new Map();
  const selected=el('select',{'aria-label':'执行版本'},...(versions.length?versions:[{revision:item.revision}]).map(version=>
    option(version.revision,'v'+version.revision+(version.revision===item.execution_revision?' · 执行版本':''),version.revision===item.revision)));
  const mode=el('select',{'aria-label':'任务来源'},option('new','输入新任务',!useCases),option('cases','预设用例',useCases),option('replay','按 Run ID 重跑'));
  const runID=el('input',{list:'debug-replay-runs',maxlength:64,placeholder:'选一条记录或粘贴 Run ID',autocomplete:'off'});
  const runs=el('datalist',{id:'debug-replay-runs'});
  const replayStatus=el('small',{role:'status',hidden:true});
  const retry=el('button',{type:'button',class:'trial-action',hidden:true,onclick:loadReplayRuns},'重试加载');
  const replay=el('div',{class:'debug-replay',hidden:true},field('Run ID',runID),runs,
    el('small',{},'使用原任务材料，按所选版本创建一条新执行记录。'),replayStatus,retry);
  const fields=el('div',{class:'debug-inputs'});
  const result=el('div',{'aria-live':'polite'});
  const session=el('div');
  const connection=el('p',{class:'muted',hidden:true});
  const submit=el('button',{class:'primary'},'开始试跑');
  const cases=casePanel(path,api,editable,updateSubmit);
  const form=el('form',{class:'agent-editor-card trial-form'},el('h2',{},'任务输入'),
    el('div',{class:'debug-selectors'},field('执行版本',el('span',{class:'model-select'},selected)),
      field('任务来源',el('span',{class:'model-select'},mode))),
    fields,cases.root,replay,connection,el('p',{class:'muted'},'按正式版本真实调用。若要修改配置或局部验证，请进入开发页。'),submit);
  let active=null, loading=0, submitting=false;
  let replayRuns=[], loadingReplay=false;

  async function loadReplayRuns(){
    if(loadingReplay)return;
    loadingReplay=true;
    retry.hidden=true;
    replayStatus.hidden=false;
    replayStatus.textContent='正在读取历史任务…';
    try{
      replayRuns=await api(path+'/replay-runs');
      runs.replaceChildren(...replayRuns.map(run=>
        el('option',{value:run.run_id,label:'v'+run.revision+(run.input_preview?' · '+run.input_preview:'')})));
      replayStatus.hidden=replayRuns.length>0;
      replayStatus.textContent=replayRuns.length?'':'暂无近期历史任务，可以直接粘贴 Run ID。';
    }catch{
      replayStatus.textContent='历史任务加载失败，可以直接粘贴 Run ID。';
      retry.hidden=false;
    }finally{
      loadingReplay=false;
    }
  }

  function inputFields(revision){
    const key=String(revision.revision);
    if(inputsByRevision.has(key))return inputsByRevision.get(key);
    const data=taskFields(revision.definition);
    inputsByRevision.set(key,data);
    return data;
  }

  function connectionReady(){
    const d=active?.definition;
    return d && (d.hasModelKey || (d.flow?.length && d.flow.every(n=>n.type==='function')));
  }
  function updateSubmit(){
    submit.disabled=submitting||!active?.enabled||!connectionReady()||
      (mode.value==='cases'&&!cases.ready());
  }

  function render(){
    const useReplay=mode.value==='replay';
    runID.required=useReplay;
    replay.hidden=!useReplay;
    cases.display(active,mode.value==='cases',submitting);
    fields.replaceChildren(...(active&&mode.value==='new'?[inputFields(active).list]:[]));
    submit.textContent=useReplay?'重新运行':'开始试跑';
    updateSubmit();
    connection.hidden=!active||active.enabled&&connectionReady();
    if(active&&!connection.hidden){
      connection.replaceChildren(active.enabled?'模型连接尚未配置。':'此智能体已停用');
      if(active.enabled&&editable)connection.append(link('编辑最新配置','agents/'+item.id+'/edit'));
    }
  }

  async function selectRevision(){
    const key=selected.value, ticket=++loading;
    active=metadata.get(key)||null;
    result.textContent=active?'':'正在读取版本…';
    render();
    if(active)return;
    try{
      const next=await api(path+'/revisions/'+key);
      metadata.set(key,next);
      if(ticket!==loading)return;
      active=next;
      result.textContent='';
      render();
    }catch(err){
      if(ticket===loading)result.textContent=err.message;
    }
  }
  // A replay supplies the input. Never replace a manually selected target revision.
  let revisionChosen=false;
  selected.onchange=()=>{
    revisionChosen=true;
    selectRevision();
  };
  mode.onchange=()=>{
    render();
    if(mode.value==='replay')loadReplayRuns();
  };
  runID.oninput=()=>{
    if(revisionChosen)return;
    const source=replayRuns.find(run=>run.run_id===runID.value.trim());
    if(!source)return;
    const revision=String(source.revision);
    if(selected.value!==revision&&versions.some(version=>String(version.revision)===revision)){
      selected.value=revision;
      selectRevision();
    }
  };

  function showRun(id,version,remember){
    const debug='#/agents/'+item.id+'/v/'+version+'/debug?'+new URLSearchParams({run:id});
    if(remember)history.replaceState(history.state,'',debug);
    session.replaceChildren(taskDetail(item.id,id,api,debug,{inline:true}));
  }

  form.onsubmit=async event=>{
    event.preventDefault();
    if(submit.disabled||!active)return;
    const version=active.revision, origin=location.hash;
    const payload=mode.value==='replay'?{replay_run_id:runID.value.trim()}:{input:mode.value==='cases'?cases.read():inputFields(active).read()};
    submitting=true;
    selected.disabled=mode.disabled=runID.disabled=true;
    render();
    result.textContent='正在提交…';
    try{
      const reply=await api(path+'/revisions/'+version+'/tasks','POST',payload);
      if(form.isConnected&&location.hash===origin){
        result.textContent='';
        showRun(reply.run_id,version,true);
      }
    }catch(err){
      result.replaceChildren(el('p',{class:'notice',role:'alert'},err.message));
    }finally{
      submitting=false;
      selected.disabled=mode.disabled=runID.disabled=false;
      render();
    }
  };
  selectRevision();
  if(/^run_[a-f0-9]{32}$/.test(debugRun||''))showRun(debugRun,item.revision,false);
  return el('div',{class:'agent-config'},form,result,session);
}
