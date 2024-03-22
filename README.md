# SM4-Golang-Dispatcher

#### 介绍
用于后端加密解密难以改动，启动一个代理服务

#### 软件架构
软件架构说明


#### 安装教程

   GoLand 或者其他 导入运行

   打包运行 ./build就行了

#### 使用说明

SM4ZServer-windows-amd64  --port 18090 --sm4key 1809012345678910 --target 192.168.1.126:8080 --datakey data_key
                                                
--port      是当前转发服务的端口        port       不填默认=18090

--sm4key 是当前加解密的SM4key     sm4key 不填默认 =1809012345678910 

--target    是目标服务的地址              target    不填默认 =127.0.0.1:8080，只填端口 比如8080  默认转发到127.0.0.1:8080

--datakey 是请求参数名称                 datakey  不填默认 =data  get  是?data=sm4(xx=xx&xx=xx)    post 是 {data: "sm4(xx=xx&xx=xx) "  }

#### 参与贡献

1.  Fork 本仓库
2.  新建 Feat_xxx 分支
3.  提交代码
4.  新建 Pull Request


#### 特技

1.  使用 Readme\_XXX.md 来支持不同的语言，例如 Readme\_en.md, Readme\_zh.md
2.  Gitee 官方博客 [blog.gitee.com](https://blog.gitee.com)
3.  你可以 [https://gitee.com/explore](https://gitee.com/explore) 这个地址来了解 Gitee 上的优秀开源项目
4.  [GVP](https://gitee.com/gvp) 全称是 Gitee 最有价值开源项目，是综合评定出的优秀开源项目
5.  Gitee 官方提供的使用手册 [https://gitee.com/help](https://gitee.com/help)
6.  Gitee 封面人物是一档用来展示 Gitee 会员风采的栏目 [https://gitee.com/gitee-stars/](https://gitee.com/gitee-stars/)
