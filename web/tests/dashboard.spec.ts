import {test,expect} from '@playwright/test';
test('live registry dashboard: login, artifact details, administration, mobile',async({page})=>{
 const errors:string[]=[];page.on('pageerror',e=>errors.push(e.message));
 await page.goto('/');await expect(page.getByRole('heading',{name:/Infrastructure starts/})).toBeVisible();
 await page.getByLabel('Registry API token').fill(process.env.MVR_E2E_TOKEN!);
 await page.getByRole('button',{name:'Open registry'}).click();
 await expect(page.getByRole('heading',{name:'Overview',exact:true})).toBeVisible();
 await expect(page.getByText('e2e-guest').first()).toBeVisible();
 await page.screenshot({path:'/tmp/mvr-overview.png',fullPage:true});
 await page.getByRole('button',{name:'Artifacts',exact:true}).click();
 await page.getByRole('cell',{name:'e2e-guest',exact:true}).click();
 await expect(page.getByRole('heading',{name:'e2e-guest',exact:true})).toBeVisible();
 await expect(page.getByText('verified publisher',{exact:true})).toBeVisible();
 await page.getByRole('button',{name:'Verify objects',exact:true}).click();
 await expect(page.getByText('Integrity: true; authenticity: true')).toBeVisible();
 for(const name of ['Hosts','Transfers','Cache','Replication','Storage','Publishers','API tokens','Users & organizations','Audit log','Retention','Settings']){
  await page.getByRole('button',{name,exact:true}).click();
  await expect(page.getByRole('heading',{name,exact:true})).toBeVisible();
  await expect(page.getByText('Loading registry data…')).not.toBeVisible();
  await expect(page.getByRole('alert')).toHaveCount(0);
 }
 await page.getByRole('button',{name:'API tokens',exact:true}).click();
 await page.getByLabel('subject',{exact:true}).fill('browser-reader');
 await page.getByRole('button',{name:'Create API token',exact:true}).click();
 await expect(page.locator('pre').filter({hasText:'store this token now'})).toBeVisible();
 await page.getByRole('button',{name:'Overview',exact:true}).click();
 await page.setViewportSize({width:390,height:844});
 await expect(page.getByRole('heading',{name:'Overview',exact:true})).toBeVisible();
 await page.screenshot({path:'/tmp/mvr-mobile.png',fullPage:true});
 expect(errors).toEqual([]);
});
