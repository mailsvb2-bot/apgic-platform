const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const cursor=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\.[0-9a-f]{64}$/;
export type AcademyCatalogPage<T>={courses:T[];next_cursor?:string;after_cursor?:string};
export type AcademyCatalogSelection={after?:string;selected?:string};
export function academyCatalogPath({after,selected}:AcademyCatalogSelection={}):string{
 if((after&&!cursor.test(after))||(selected&&!uuid.test(selected))||(after&&selected))throw Error("Некорректная страница каталога.");
 return "/v1/academy/courses"+(after?"?after="+encodeURIComponent(after):selected?"?selected="+encodeURIComponent(selected):"");
}
export function requireAcademyCatalogPage<T extends {id:string}>(value:unknown,{after,selected}:AcademyCatalogSelection={}):AcademyCatalogPage<T>{
 const fail=()=>Error("Каталог изменился или не подтверждён. Обновите список.");
 if(!value||typeof value!=="object")throw fail();
 const page=value as AcademyCatalogPage<T>;
 if(!Array.isArray(page.courses)||page.courses.length>100||page.after_cursor!==after)throw fail();
 const seen=new Set(after?[after.slice(0,36)]:[]);
 for(const c of page.courses){
  if(!c||typeof c.id!=="string"||!c.id||seen.has(c.id)||((after||selected||page.next_cursor!==undefined)&&!uuid.test(c.id)))throw fail();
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
