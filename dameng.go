package dameng

import (
	"net"
	"net/url"
	"strconv"
)

// DriverName 数据库驱动、连接字符串协议名称
const DriverName = "dm"

// BuildUrl 构建达梦数据库连接字符串
//
//   - 如： dm://user:password@host:port?schema=SYSDBA[&propName2=propValue2]…
//   - 若要指定用户登录后的当前模式，请在 options 中设置 schema，缺省为用户的默认模式，如 SYSDBA
//   - 参考链接： https://eco.dameng.com/document/dm/zh-cn/pm/go-rogramming-guide.html#11.3%20%E8%BF%9E%E6%8E%A5%E4%B8%B2%E5%B1%9E%E6%80%A7%E8%AF%B4%E6%98%8E
//
// 数组类属性（如 keyWords）请将多个值以英文逗号分隔，放入同一个 urlOptions 键值中，例如：
//
//	map[string]string{"keyWords": "value1,value2,value3"}
//
// 多个 urlOptions 中出现同名键时仅最后一个生效，请勿通过重复键或传递多个含同名键的 map 来表达数组值
func BuildUrl(user, password, host string, port int, urlOptions ...map[string]string) string {
	propQuery := url.Values{}
	for _, option := range urlOptions {
		for key, value := range option {
			propQuery.Add(key, value)
		}
	}

	dmUrl := &url.URL{
		Scheme:   DriverName,
		User:     url.UserPassword(user, password),
		Host:     net.JoinHostPort(host, strconv.Itoa(port)),
		RawQuery: propQuery.Encode(),
	}
	return dmUrl.String()
}
