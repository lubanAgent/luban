import {agentInput} from './agent-io.js';
import {importWorkflow} from './workflow-import.js';
import {el, button, field, text, area, bindings, option, link} from './controls.js';
import {functionRegistration, functionBinding, reviewImportedFunctions} from './workflow-functions.js';

const efforts = new Map([['','默认'], ['off','关闭'], ['low','低'], ['medium','中'], ['high','高']]);
export const reasoningLabel = effort => efforts.get(effort) ?? efforts.get('');

function modelSelect(select) {
  return el('span',{class:'model-select'},select);
}

function modelPicker(current, models) {
  current = (current || '').trim();
  const placeholder=option('',models.length ? '请选择模型' : '请先登记模型',!current);
  placeholder.disabled=true;
  const select=el('select',{required:true},placeholder,...models.map(name=>option(name,name,name===current)));
  if(current&&!models.includes(current))select.append(option(current,current+'（当前配置）',true));
  return select;
}

function reasoningPicker(current) {
  return el('select',{},...[...efforts].map(([value,label]) => option(value,label,value===(current||''))));
}

function dependencyPanel(d, skills, tools, defaults=false) {
  const deps = bindings(d, skills, tools, defaults);
  const summary=el('h3');
  const refresh=()=>{
    const chosen=deps.read();
    summary.textContent='绑定能力 · Skill '+chosen.skills.length+' / Tool '+chosen.tools.length;
  };
  deps.rows.addEventListener('selectionchange',refresh);
  refresh();
  return {node:el('section',{class:'resource-bindings'},summary,deps.rows),read:deps.read};
}

function connectionPicker(d,mcpConnections){
  const selectedMCP=new Set(d.mcp_connections||[]);
  const mcpPicker=el('section',{class:'resource-bindings'},el('h3',{},'绑定 MCP 连接'));
  const availableMCP=mcpConnections.filter(conn=>conn.enabled||selectedMCP.has(conn.id));
  for(const conn of availableMCP){
    const check=el('input',{type:'checkbox',checked:selectedMCP.has(conn.id)});
    check.onchange=()=>{
      if(check.checked)selectedMCP.add(conn.id);
      else selectedMCP.delete(conn.id);
    };
    mcpPicker.append(el('div',{class:'choice'},el('label',{},check,conn.connection_key+(conn.enabled?'':'（已停用）'))));
  }
  for(const id of [...selectedMCP].filter(id=>!availableMCP.some(conn=>conn.id===id))){
    const check=el('input',{type:'checkbox',checked:true});
    check.onchange=()=>{if(check.checked)selectedMCP.add(id);else selectedMCP.delete(id);};
    mcpPicker.append(el('div',{class:'choice'},el('label',{},check,'连接 #'+id+'（不可用）')));
  }
  return {node:mcpPicker.childElementCount>1?mcpPicker:null,read:()=>[...selectedMCP]};
}

function stepFields(step, skills, tools, models, functions, registration, mcpConnections, defaults=false) {
  const isModel = step.type === 'model';
  const name = text(step.name, true);
  name.placeholder = isModel ? '例如：生成会议纪要' : '例如：整理输入文本';
  const body = el('div',{class:'node-fields'},field('节点名称',name));
  if (!isModel) {
    const bind=functionBinding(step,functions,registration);
    body.append(bind.node);
    return {type:step.type,body,name,read:()=>({type:step.type,name:name.value.trim(),...bind.read()})};
  }
  const prompt = area(step.systemPrompt,10);
  prompt.required = true;
  const model = modelPicker(step.modelName,models);
  const reasoning = reasoningPicker(step.reasoningEffort);
  const deps = dependencyPanel(step, skills, tools, defaults);
  const mcp=connectionPicker(step,mcpConnections);
  prompt.placeholder='描述这个节点要完成的任务、可用的资料和期望的输出。';
  const temperature=el('input',{type:'number',inputmode:'decimal',min:'0',max:'2',step:'any',placeholder:'例如 0.7',value:step.temperature??''});
  const loops=el('input',{type:'number',min:'1',step:'1',value:step.maxLoopCount??''});
  body.append(el('section',{class:'node-model-settings'},el('h3',{},'模型设置'),
    el('div',{class:'node-model-fields'},field('模型名',modelSelect(model)),field('思考程度',modelSelect(reasoning)),
      field('温度',temperature),field('最大循环次数',loops))),
    el('div',{class:'prompt-editor'},field('提示词',prompt)),deps.node,mcp.node);
  return {
    type:step.type, body, name,
    read() {
      return {type:step.type,name:name.value.trim(),modelName:model.value,reasoningEffort:reasoning.value,systemPrompt:prompt.value,
        temperature:temperature.value===''?undefined:temperature.valueAsNumber,
        maxLoopCount:loops.value===''?undefined:loops.valueAsNumber,...deps.read(),mcp_connections:mcp.read()};
    }
  };
}

function createStep(step,...args){
  const fields=stepFields(step,...args);
  const uid=step.node_uid||crypto.randomUUID();
  return {...fields,uid,read:()=>({...fields.read(),node_uid:uid})};
}

export function agentDesigner(d, skills, tools, models, functions, onImport, newAgent=false, mcpConnections=[]) {
  const panel=el('section',{class:'design-panel'});
  let sourceProject=d.projectKey||'',sourceApp=d.sourceAppKey||'';
  const registration=functionRegistration(functions);
  const stepView=step=>createStep(step,skills,tools,models,functions,registration,mcpConnections);
  const steps=(d.flow||[]).map(stepView);
  if(!steps.length){
    // Older Loop revisions store their only node on the Agent itself.
    const first={type:'model',name:d.name||'生成回复',modelName:d.model,systemPrompt:d.prompt,
      reasoningEffort:d.reasoningEffort,maxLoopCount:d.maxLoopCount??5,skills:d.skills,
      tools:d.tools,mcp_connections:d.mcp_connections};
    steps.push(createStep(first,skills,tools,models,functions,registration,mcpConnections,newAgent));
  }
  let active=0;
  const outline=el('nav',{class:'step-list','aria-label':'执行节点'});
  const stepEditor=el('section',{class:'node-editor','aria-label':'当前节点'});
  const count=el('small',{class:'muted'});
  const addSteps=el('div',{class:'outline-actions'},
    button('＋ 模型节点',()=>add('model')),button('＋ 函数节点',()=>add('function')));
  const timeline=el('div',{class:'flow-layout'},el('div',{class:'outline'},el('div',{class:'outline-heading'},'步骤顺序',count),outline,addSteps),stepEditor);
  function move(offset) {
    const next=active+offset;
    if(next<0||next>=steps.length)return;
    const [picked]=steps.splice(active,1);
    steps.splice(next,0,picked);active=next;paintSteps(true);
  }
  function dirty(){panel.dispatchEvent(new Event('change',{bubbles:true}));}
  function paintSteps(changed=false) {
    if(changed)dirty();
    count.textContent=steps.length+' 个节点';
    active=Math.max(0,Math.min(active,steps.length-1));
    outline.replaceChildren();stepEditor.replaceChildren();
    for(const [index,step] of steps.entries()){
      const typeName=step.type==='model'?'模型':'函数';
      const label=el('span');
      const pick=el('button',{type:'button',class:'step-link',draggable:'true','data-uid':step.uid,'aria-current':index===active?'step':undefined,
        onclick:()=>{active=index;paintSteps();outline.querySelector('[aria-current=step]')?.focus({preventScroll:true});}},
        el('span',{class:'step-num'},String(index+1).padStart(2,'0')),
        el('span',{class:'step-copy'},label,el('small',{},typeName)));
      step.name.oninput=()=>{label.title=label.textContent=step.name.value||'未命名节点';};
      step.name.oninput();
      pick.ondragstart=e=>e.dataTransfer.setData('application/x-luban-step',step.uid);
      pick.ondragover=e=>{if(e.dataTransfer.types.includes('application/x-luban-step'))e.preventDefault();};
      pick.ondrop=e=>{
        e.preventDefault();
        const source=steps.findIndex(s=>s.uid===e.dataTransfer.getData('application/x-luban-step'));
        if(source>=0&&source!==index){active=source;move(index-source);}
      };
      outline.append(pick);
    }
    panel.dispatchEvent(new CustomEvent('selectnode',{detail:steps[active]?.uid}));
    if(!steps.length){stepEditor.append(el('p',{class:'empty'},'添加第一个模型或函数节点'));return;}
    const step=steps[active];
    const up=button('上移',()=>move(-1)), down=button('下移',()=>move(1));
    up.disabled=active===0;down.disabled=active===steps.length-1;
    const remove=button('移除',()=>{steps.splice(active,1);paintSteps(true);});
    const duplicate=button('复制',()=>{
      if(steps.length>=64)return;
      const copy=step.read();
      steps.splice(++active,0,stepView({...copy,name:copy.name+' 副本',node_uid:undefined}));
      paintSteps(true);
    });
    stepEditor.append(el('header',{},el('div',{class:'node-heading'},el('strong',{},step.type==='model'?'模型节点':'函数节点'),el('small',{},'第 '+(active+1)+' 步')),
      el('div',{class:'step-actions'},up,down,duplicate,remove)),step.body);
    revealActiveStep();
  }
  function revealActiveStep() {
    const current = outline.querySelector('[aria-current=step]');
    if(!current)return;
    const row = current.getBoundingClientRect(), list = outline.getBoundingClientRect();
    if(row.top<list.top)outline.scrollTop += row.top-list.top;
    else if(row.bottom>list.bottom)outline.scrollTop += row.bottom-list.bottom;
  }
  function add(type) {
    if(steps.length>=64){feedback.textContent='最多支持 64 个步骤';return;}
    active=Math.min(active+1,steps.length);
    steps.splice(active,0,stepView({type}));paintSteps(true);steps[active].name.focus();
  }
  const schema=agentInput(d.input_schema);
  const importFile=el('input',{type:'file',accept:'.json',hidden:true,'aria-label':'选择 agents.json'});
  const feedback=el('p',{class:'notice',role:'alert'});
  const imported=el('p',{class:'workflow-source muted',role:'status',hidden:true});
  const agentChoice=el('select',{'aria-label':'选择要导入的 Agent'});
  let source={}, sourceFilename='', preview=null;
  const dependencies=el('div');
  const refreshCatalog=button('重新检查依赖',async()=>{
    refreshCatalog.disabled=true;
    try{
      const catalog=await functions.refresh();
      skills.splice(0,skills.length,...catalog.skills);
      tools.splice(0,tools.length,...catalog.tools);
      models.splice(0,models.length,...catalog.models);
      functions.items.splice(0,functions.items.length,...catalog.functions);
      reviewSelection();
    }catch(err){feedback.textContent=err.message;}
    finally{refreshCatalog.disabled=false;}
  });
  function reviewSelection(){
    preview=null;dependencies.replaceChildren();confirm.disabled=true;
    try{
      const result=importWorkflow(agentChoice.value,source[agentChoice.value],skills,tools);
      const requiredModels=[...new Set(result.flow.filter(step=>step.type==='model').map(step=>step.modelName))];
      const rows=[
        ...requiredModels.map(name=>['模型',name,models.includes(name)?'已登记':'待登记，可在节点中更换']),
        ...result.dependencies.map(({label,key,item})=>[label,item?.name||key,
          !item?'未找到可用资源，请检查登记、启用和权限':label==='Skill'?'已匹配 v'+item.head_no:
            item.unavailableReason||'已匹配'])
      ];
      if(rows.length){
        dependencies.append(el('h3',{},'适配清单'),el('ul',{class:'import-dependencies'},
          ...rows.map(([kind,name,status])=>el('li',{},el('strong',{},kind+' · '+name),el('small',{},status)))));
      }
      const functionsReview=reviewImportedFunctions(result,functions,registration);
      dependencies.append(functionsReview.node);
      preview={result,functionsReview};
      confirm.disabled=result.dependencies.some(({item})=>!item);
      if(confirm.disabled)dependencies.append(el('a',{href:'#/skills',target:'_blank',rel:'noopener'},'打开能力库'));
      feedback.textContent='';
    }catch(e){feedback.textContent=e.message;}
  }
  const confirm=button('应用到表单',()=>{
    if(!preview)return;
    const {result,functionsReview}=preview;
    sourceProject=result.projectKey;sourceApp=result.appKey;onImport(result);
    steps.splice(0,steps.length,...functionsReview.apply().map(stepView));
    active=Math.max(steps.findIndex(step=>step.type==='model'),0);
    paintSteps(true);review.hidden=true;preview=null;
    imported.textContent='已导入 '+sourceFilename+' · '+result.appKey;
    imported.hidden=false;feedback.textContent='';
  });
  const review=el('div',{class:'import-review',hidden:true},el('small',{},'核对依赖后可应用到表单。应用会替换当前步骤。'),
    agentChoice,dependencies,el('div',{class:'actions'},refreshCatalog,confirm));
  agentChoice.onchange=reviewSelection;
  importFile.onchange=async()=>{
    const file=importFile.files[0];if(!file)return;
    try{
      if(file.size>2*1024*1024)throw Error('配置文件超过 2 MiB');
      const value=JSON.parse(await file.text());
      const keys=Object.keys(value||{}).filter(k=>Array.isArray(value[k]?.flow));
      if(!keys.length)throw Error('请选择使用 appKey → flow 格式的 agents.json');
      source=value;sourceFilename=file.name;
      agentChoice.replaceChildren(...keys.map(k=>option(k,k+' · '+value[k].flow.length+' 个节点')));
      review.hidden=false;reviewSelection();
    }catch(e){review.hidden=true;feedback.textContent=e.message;}finally{importFile.value='';}
  };
  paintSteps();
  panel.append(schema.node,
    el('section',{class:'agent-flow'},el('div',{class:'toolbar'},el('h2',{},'执行节点'),
      button('导入 agents.json',()=>importFile.click())),importFile,review,feedback,imported,timeline),registration.node);
  function bindSkill(skillID,value,includeActive=false){
    for(const [i,step] of steps.entries()){
      if(step.type!=='model')continue;
      const data=step.read();
      if(!data.skills.some(b=>b.id===skillID)&&(!includeActive||i!==active))continue;
      data.skills=[...data.skills.filter(b=>b.id!==skillID),value];
      steps[i]=stepView(data);
    }
    paintSteps(true);
  }
  panel.addEventListener('selectionchange',event=>{
    const chosen=steps[active]?.read().skills||[];
    for(const ref of chosen){
      const previous=steps.map(s=>s.read().skills?.find(b=>b.id===ref.id))
        .find(b=>b&&(b.revision!==ref.revision||b.draft_id!==ref.draft_id));
      if(!previous)continue;
      const names=steps.filter(s=>s.read().skills?.some(b=>b.id===ref.id)).map(s=>s.name.value);
      const ok=window.confirm('同一 Skill 在所有节点使用同一份内容。同步切换以下节点？\n'+names.join('、'));
      bindSkill(ref.id,ok?ref:previous);
    }
  });
  return {node:panel, active:()=>steps[active]?.uid, flow:()=>steps.map(s=>s.read()),bindSkill,
    select(uid){const i=steps.findIndex(s=>s.uid===uid);if(i>=0){active=i;paintSteps();}return i>=0;},
    read(strict=false){
    if(strict&&!steps.length) throw Error('请先添加一个执行节点');
    const flow=steps.map(step=>step.read());
    if(strict)for(const [i,node] of flow.entries()){
      if(steps[i].body.querySelector(':invalid') || !node.name || (node.type==='function'?!node.func:!node.modelName || !node.systemPrompt.trim())){
        active=i;paintSteps();steps[i].body.querySelector(':invalid')?.focus();
        steps[i].body.querySelector(':invalid')?.reportValidity();
        throw Error('请检查第 '+(i+1)+' 步的名称和'+(node.type==='function'?'函数引用':'模型设置及提示词'));
      }
    }
    return {projectKey:sourceProject,sourceAppKey:sourceApp,artifacts:d.artifacts,
      flow,input_schema:schema.read(),output_schema:d.output_schema??null};
  }};
}

export function flowDetail(flow, skills, tools, mcp=[]) {
  const timeline=el('div',{class:'timeline'});
  for(const [i,step] of (flow||[]).entries()){
    const label=step.type==='function'?'函数 · '+step.func:'模型 · '+(step.modelName||'默认模型');
    const lines=el('div',{class:'step-fields'},el('p',{},step.function_id?link(label,'functions/'+step.function_id):label));
    if(step.type==='model'){
      const settings=['思考程度 '+reasoningLabel(step.reasoningEffort)];
      if(step.temperature!=null)settings.push('温度 '+step.temperature);
      if(step.maxLoopCount!=null)settings.push('循环上限 '+step.maxLoopCount);
      lines.append(el('small',{},settings.join(' · ')));
      lines.append(el('pre',{class:'pre'},step.systemPrompt));
      const names=[...(step.skills||[]).map(b=>(skills.find(s=>s.id===b.id&&s.revision===b.revision)?.name || '#'+b.id)+' · v'+b.revision),
        ...(step.tools||[]).map(id=>tools.find(t=>t.id===id)?.name||'#'+id),
        ...(step.mcp_connections||[]).map(id=>'MCP · '+(mcp.find(c=>c.id===id)?.name||'#'+id))];
      if(names.length) lines.append(el('small',{},names.join(' / ')));
    }
    timeline.append(el('details',{class:'flow-summary',open:true},el('summary',{},el('span',{class:'ordinal'},String(i+1)),el('strong',{},step.name),el('small',{},step.type==='model'?'模型':'函数')),lines));
  }
  return timeline;
}
