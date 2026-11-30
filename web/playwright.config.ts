import {defineConfig} from '@playwright/test';
export default defineConfig({testDir:'tests',workers:1,timeout:30000,use:{baseURL:process.env.MVR_E2E_URL,headless:true,viewport:{width:1440,height:1000}},reporter:'list'});
