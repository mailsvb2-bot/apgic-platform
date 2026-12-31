const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const cursor=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\.[0-9a-f]{64}$/;
export type AcademyCatalogPage<T>={courses:T[];next_cursor?:string;after_cursor?:string;search_query?:string};
export type AcademyCatalogSelection={after?:string;selected?:string;query?:string};
export function normalizeAcademyCatalogQuery(value:string):string{
 const term=value.trim();if(Array.from(term).length>100||/[\u0000-\u001f\u007f-\u009f]/.test(term))throw Error("Введите до 100 символов для поиска курса.");return term;
}
export function academyCatalogPath({after,selected,query}:AcademyCatalogSelection={}):string{
 const term=query===undefined?"":normalizeAcademyCatalogQuery(query);
 if((after&&!cursor.test(after))||(selected&&!uuid.test(selected))||(selected&&(after||term))||(query!==undefined&&!term))throw Error("Некорректная страница каталога.");
 const params=new URLSearchParams();if(after)params.set("after",after);if(selected)params.set("selected",selected);if(term)params.set("q",term);
 const suffix=params.toString();return "/v1/academy/courses"+(suffix?"?"+suffix:"");
}
export function requireAcademyCatalogPage<T extends {id:string}>(value:unknown,{after,selected,query}:AcademyCatalogSelection={}):AcademyCatalogPage<T>{
 const fail=()=>Error("Каталог изменился или не подтверждён. Обновите список.");
 if(!value||typeof value!=="object")throw fail();
 const page=value as AcademyCatalogPage<T>;
 if(!Array.isArray(page.courses)||page.courses.length>100||page.after_cursor!==after||page.search_query!==(query===undefined?undefined:normalizeAcademyCatalogQuery(query)))throw fail();
 const seen=new Set(after?[after.slice(0,36)]:[]);
 for(const c of page.courses){
  if(!c||typeof c.id!=="string"||!c.id||seen.has(c.id)||((after||selected||query||page.next_cursor!==undefined)&&!uuid.test(c.id)))throw fail();
  seen.add(c.id);
 }
 if(page.next_cursor!==undefined&&(!cursor.test(page.next_cursor)||page.courses.length!==100||page.next_cursor.slice(0,36)!==page.courses.at(-1)?.id))throw fail();
 if(selected&&(page.next_cursor!==undefined||page.courses.length!==1||page.courses[0].id!==selected))throw fail();
 return page;
}
export async function readAcademyCatalogPage<T extends {id:string}>(request:(path:string)=>Promise<unknown>,selection:AcademyCatalogSelection={}):Promise<AcademyCatalogPage<T>>{
 // Old server compatibility: a public link on its first page is already
 // proven by the existing unfiltered catalog. Never infer a missing item.
 const path=academyCatalogPath(selection);
 if(selection.selected){
  const first=requireAcademyCatalogPage<T>(await request(academyCatalogPath()));
  const found=first.courses.find(c=>c.id===selection.selected);
  if(found)return {courses:[found]};
 }
 return requireAcademyCatalogPage<T>(await request(path),selection);
}
