// Keep the source Agent identity for review of legacy function identifiers.
export function importWorkflow(appKey, agent, skills, tools) {
  if (!agent || !Array.isArray(agent.flow) || !agent.flow.length || agent.flow.length>64) {
    throw Error('flow 必须包含 1 至 64 个节点');
  }
  function supported(obj, keys, location) {
    const unknown=Object.keys(obj).filter(k=>!keys.includes(k));
    if (unknown.length) throw Error(location+'含暂未支持的字段：'+unknown.join(', '));
  }
  supported(agent,['projectKey','description','flow'],'Agent ');
  if(agent.projectKey!=null&&typeof agent.projectKey!=='string')throw Error('projectKey 应为文本');
  const dependencies=new Map();
  function resolve(names, catalog, label) {
    if (names==null) return [];
    if (!Array.isArray(names)) throw Error(label+' 应为标识列表');
    return names.map(key=>{
      const item=catalog.find(x=>x.enabled && x.key===key);
      if(typeof key!=='string'||!key.trim())throw Error(label+' 包含无效标识');
      dependencies.set(label+':'+key,{label,key,item});
      return item;
    }).filter(Boolean);
  }
  const flow=agent.flow.map((n,i)=>{
    const where='第 '+(i+1)+' 步';
    if(!n || typeof n!=='object' || Array.isArray(n))throw Error(where+'的节点格式无效');
    if(n.func){
      supported(n,['func','description'],where);
      if(typeof n.func!=='string')throw Error(where+'缺少函数标识');
      return {type:'function',name:n.description||n.func,func:n.func};
    }
    supported(n,['description','modelName','systemPrompt','reasoningEffort','temperature','maxLoopCount','skills','tools'],where);
    if(typeof n.modelName!=='string'||!n.modelName || typeof n.systemPrompt!=='string'||!n.systemPrompt.trim())throw Error(where+'缺少模型或指令');
    return {type:'model',name:n.description||n.modelName,modelName:n.modelName,systemPrompt:n.systemPrompt,
      reasoningEffort:n.reasoningEffort,temperature:n.temperature,maxLoopCount:n.maxLoopCount,
      skills:resolve(n.skills,skills,'Skill').map(s=>({id:s.id,revision:s.head_no})),
      tools:resolve(n.tools,tools,'Tool').map(t=>t.id)};
  });
  return {appKey,flow,dependencies:[...dependencies.values()],description:agent.description||'',projectKey:agent.projectKey?.trim()||''};
}
