const uuid=(x:unknown):x is string=>typeof x==="string"&&/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i.test(x);
export type CurriculumInput={title:string;ordinal:number;kind?:"READING"|"VIDEO"|"ASSESSMENT";body?:string;passing_score?:number;rubric_version?:string};
export type CurriculumIntent={owner:string;course:string;version:string;module:string;key:string;input:CurriculumInput};
export type CurriculumItem=CurriculumInput&{id:string;module_id?:string;version_id?:string;media_asset_ref?:string};
export function curriculumIntent(owner:string,course:string,version:string,module:string,key:string,input:CurriculumInput):CurriculumIntent {
 if(![owner,course,version,key].every(uuid)||module!==""&&!uuid(module)||Boolean(module)!==Boolean(input.kind)||!input.title.trim()||!Number.isInteger(input.ordinal)||input.ordinal<1)throw Error("Проверьте выбранный курс и материал.");
 return {owner,course,version,module,key,input:{...input,title:input.title.trim()}};
}
export function curriculumPath(intent:CurriculumIntent,read=false){const path=`/v1/academy/courses/${intent.course}/versions/${intent.version}/modules${intent.module?`/${intent.module}/lessons`:""}`;return path+"/confirmed-owner"+(read?"?request_id="+intent.key:"");}
function requireItem(value:unknown,intent:CurriculumIntent):CurriculumItem{
 const item=value as CurriculumItem|null;
 if(!item||!uuid(item.id)||item.title!==intent.input.title||item.ordinal!==intent.input.ordinal||(intent.module?(item.module_id!==intent.module||item.kind!==intent.input.kind||(item.body??"")!==(intent.input.body??"")||(item.passing_score??0)!==(intent.input.passing_score??0)||(item.rubric_version??"")!==(intent.input.rubric_version??"")||Boolean(item.media_asset_ref)):item.version_id!==intent.version))throw Error("Точное сохранение материала не подтверждено.");return item;
}
export async function confirmCurriculum(intent:CurriculumIntent,request:(path:string,body:CurriculumInput|undefined,headers:Record<string,string>)=>Promise<unknown>,current:()=>boolean,readOnly=false):Promise<CurriculumItem|null>{
 const headers={"X-Academy-Identity":intent.owner,"Idempotency-Key":intent.key};let id:string|undefined;
 if(!current())return null;
 if(!readOnly){try{const result=await request(curriculumPath(intent),intent.input,headers);if(!current())return null;id=requireItem(result,intent).id;}catch(error){if(!current())return null;const code=(error as {status?:number})?.status;if(code!==undefined&&code>=400&&code<500)throw error;}}
 const read=await request(curriculumPath(intent,true),undefined,headers) as {identity_id?:string;request_id?:string;course_id?:string;version_id?:string;item?:unknown}|null;if(!current())return null;
 if(read?.identity_id!==intent.owner)throw Object.assign(Error("Сессия автора изменена."),{status:403});
 if(read.request_id!==intent.key||read.course_id!==intent.course||read.version_id!==intent.version)throw Error("Запрос сохранения не подтверждён.");
 const item=requireItem(read.item,intent);if(id&&item.id!==id)throw Error("Сохранённый материал не совпадает с ответом.");return item;
}
