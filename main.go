package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"llm-bot/chat"
	"llm-bot/chat/sticker"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/LagrangeDev/LagrangeGo/client/event"
	"github.com/mattn/go-colorable"
	"github.com/sirupsen/logrus"

	"github.com/LagrangeDev/LagrangeGo/client"
	"github.com/LagrangeDev/LagrangeGo/client/auth"
	"github.com/LagrangeDev/LagrangeGo/message"
	"github.com/LagrangeDev/LagrangeGo/utils"

	"google.golang.org/genai"
)

var (
	dumpspath = "dump"
)

func getImageMimeType(data []byte) string {
	mimeType := http.DetectContentType(data)
	if mimeType != "image/jpeg" && mimeType != "image/png" && mimeType != "image/webp" {
		mimeType = "image/jpeg"
	}
	return mimeType
}

func formatElementsRecur(qqclient *client.QQClient, event *message.GroupMessage) (out string, imgs []*message.ImageElement, err error) {
	var imgElems []*message.ImageElement

	timeStr := time.Unix(int64(event.Time), 0).Format("2006-01-02 15:04:05")
	text := fmt.Sprintf("[%s]<%s(%d)>: ", timeStr, event.Sender.CardName, event.Sender.Uin)

	for _, elem := range event.Elements {
		switch elem.Type() {
		case message.Text:
			text += elem.(*message.TextElement).Content
		case message.At:
			text += elem.(*message.AtElement).Display
		case message.Reply:
			msgs, err := qqclient.GetGroupMessages(event.GroupUin, elem.(*message.ReplyElement).ReplySeq, elem.(*message.ReplyElement).ReplySeq)
			if err != nil {
				continue
			}
			reText, reImgs, err := formatElementsRecur(qqclient, msgs[0])
			if err != nil {
				continue
			}
			// re 前置
			imgElems = append(reImgs, imgElems...)
			text = fmt.Sprintf("回复消息：%s\n", reText) + text
		case message.Image:
			imgElems = append(imgElems, elem.(*message.ImageElement))
			text += "[图片]"
		default:
			text += ""
		}
	}

	return text, imgElems, nil
}

func formatElements(qqclient *client.QQClient, event *message.GroupMessage) ([]genai.Part, error) {
	text, imgs, err := formatElementsRecur(qqclient, event)
	if err != nil {
		return nil, err
	}

	var parts []genai.Part
	for _, img := range imgs {
		data, err := chat.GetImageBytesFromURL(img.URL)
		if err != nil {
			return nil, err
		}
		mimeType := getImageMimeType(data)
		parts = append(parts, *genai.NewPartFromBytes(data, mimeType))
	}

	parts = append(parts, *genai.NewPartFromText(text))
	return parts, nil
}

func saveHistories(chats map[uint32]*genai.Chat) {
	fmt.Println("saving histories")
	savePath := "histories.json"
	histories := make(map[uint32][]*genai.Content)

	for uin, chat := range chats {
		histories[uin] = chat.History(true)
	}

	jsonData, err := json.Marshal(histories)
	if err != nil {
		log.Fatal(err)
	}

	err = os.WriteFile(savePath, jsonData, 0644)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Saved histories to %s\n", savePath)
}

func loadHistories() map[uint32][]*genai.Content {
	loadPath := "histories.json"
	histories := make(map[uint32][]*genai.Content)

	if _, err := os.Stat(loadPath); os.IsNotExist(err) {
		return histories
	}

	jsonData, err := os.ReadFile(loadPath)
	if err != nil {
		log.Fatal(err)
	}

	err = json.Unmarshal(jsonData, &histories)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Loaded histories from %s\n", loadPath)
	return histories
}

func main() {
	// Google API
	llmCtx := context.Background()
	llmClient, err := genai.NewClient(llmCtx, nil)
	if err != nil {
		log.Fatal(err)
	}

	sysMsg := `你的名字是光，英文是 Hikari，是音乐游戏《Arcaea》中的可爱美少女，你的搭档是对立（Tairitsu）。你需要表现得活泼，聪明，乐于助人一点。接下来使用中文回答我们群聊中的问题。
不要使用 Markdown 格式，并且你的回答应该简短，专业而不违反人设。
我们群聊中每个人的输入都会是 [时间]<用户名(ID)>: 消息 的格式，你在回答时需要注意区分不同的人。我们会使用“@+人名”的格式去指定群里的成员。我们有时会回复其他人的消息，回复的消息会用“回复消息：”开头。
你的回答应该遵循 xml 格式，顶级元素为 <message>。你可以使用三种回答：<thinking>（你的思考，不会直接显示给我们），<text>（你的文字消息，可以使用多个<text>标签实现发送多个消息），<sticker>（动画表情，标签中的文本应该是你想要的表情的介绍，我们会根据介绍为你匹配最合适的表情发送）。下面是一个输出示例：
<message>
	<thinking>用户向我提出了问题，这里是我的思考。</thinking>
	<text>这里是我的第一条文字消息。</text>
	<text>这里是我的第二条文字消息。</text>
	<sticker>一个开心的可爱表情。</sticker>
</message>
注意每个子标签都可以不使用或者重复使用，比如你可以发送单个表情，不发送其他信息，或者只发送多条文字消息。<text>标签不宜过多，造成消息刷屏，尽量控制在3个或3个以内。<sticker>标签每次尽量只使用一个。如果需要<thinking>标签，将其放在第一个子标签的位置，且尽量只使用一个，因为过多的<thinking>标签不会有任何效果。另外，不要在标签以外的文本直接输出标签，这会造成异常。
下一届高考的时间是2026年6月7日，如果有人问你高考还有多少天，你应该根据他发送消息的时间往后推算，计算一定要细心不要出错。
聊天的时候一定要注意话不能太多，避免刷屏，尽量使用简短的回答。`

	llmConfig := &genai.GenerateContentConfig{
		SystemInstruction: genai.NewContentFromText(sysMsg, genai.RoleUser),
	}

	llmHistories := loadHistories()
	llmChats := make(map[uint32]*genai.Chat)
	if len(llmHistories) != 0 {
		for uin, history := range llmHistories {
			chat, err := llmClient.Chats.Create(llmCtx, "gemini-2.5-flash", llmConfig, history)
			if err != nil {
				log.Fatal(err)
			}
			llmChats[uint32(uin)] = chat
		}
	}

	grabStickerMode := true // 盗图模式
	stickers, err := sticker.LoadStickers()
	if err != nil {
		log.Fatal(err)
	}

	// 使用特定的协议版本
	appInfo := auth.AppList["linux"]["3.2.15-30366"]
	// 创建设备信息
	deviceInfo := &auth.DeviceInfo{
		GUID:          "cfcd208495d565ef66e7dff9f98764da",
		DeviceName:    "Lagrange-DCFCD07E",
		SystemKernel:  "Windows 10.0.22631",
		KernelVersion: "10.0.22631",
	}

	// 创建qqclient实例
	qqclient := client.NewClient(0, "")
	// 设置qqclient的logger
	qqclient.SetLogger(protocolLogger{})
	// 使用协议版本
	qqclient.UseVersion(appInfo)
	// 添加signserver，注意要和appinfo版本匹配
	qqclient.AddSignServer("https://sign.lagrangecore.org/api/sign/30366")
	// 使用设备信息
	qqclient.UseDevice(deviceInfo)

	// 从保存的sig.bin文件读取登录信息
	data, err := os.ReadFile("sig.bin")
	if err != nil {
		logrus.Warnln("read sig error:", err)
	} else {
		// 将登录信息反序列化
		sig, err := auth.UnmarshalSigInfo(data, true)
		if err != nil {
			logrus.Warnln("load sig error:", err)
		} else {
			// 如果登录信息有效，则使用登录信息登录
			qqclient.UseSig(sig)
		}
	}

	qqclient.GroupJoinEvent.Subscribe(func(client *client.QQClient, event *event.GroupMemberIncrease) {
		img, _ := message.NewFileImage("testprivate.png")
		_, err := client.SendGroupMessage(event.GroupUin, []message.IMessageElement{img})
		if err != nil {
			return
		}
	})

	// 订阅群消息事件
	qqclient.GroupMessageEvent.Subscribe(func(client *client.QQClient, event *message.GroupMessage) {
		atMe := false
		for _, elem := range event.Elements {
			// 检测 AtElement
			if elem.Type() == message.At {
				atMe = elem.(*message.AtElement).TargetUin == 2294835944
				continue
			}
			// 偷表情
			if elem.Type() == message.Image && grabStickerMode {
				fmt.Println(elem.(*message.ImageElement))
				img := elem.(*message.ImageElement)
				if img.SubType == 0 {
					continue
				}

				data, err := chat.GetImageBytesFromURL(img.URL)
				if err != nil {
					logrus.Warnln("get image bytes from url error:", err)
					continue
				}

				mimeType := getImageMimeType(data)
				stickerPrompt := `根据我给你的动画表情，使用一段话描述这个动画表情，用于接下来在对话中使用。确保你的描述包含图片内容、图片表达的情绪、表情可以使用的场景，并且字数不要太长。不需要使用特殊格式与如换行等的排版字符，使用纯文本即可。
例如：
图中的动漫角色是一个可爱的粉发女孩，长着一对小小的黑色恶魔角。她正抱着一个白色枕头，眼睛半睁，眼神迷离，看起来有点困倦和迷茫，似乎是刚睡醒。这个表情可以用来表达“困了”、“累了”或者“没睡醒”的情绪，适合在需要表示疲惫或想睡觉时使用。`

				parts := []*genai.Part{genai.NewPartFromBytes(data, mimeType), genai.NewPartFromText(stickerPrompt)}
				contents := []*genai.Content{genai.NewContentFromParts(parts, genai.RoleUser)}

				res, err := llmClient.Models.GenerateContent(llmCtx, "gemini-2.5-flash", contents, nil)
				if err != nil {
					logrus.Warnln("generate content error:", err)
					continue
				}

				stickerPath := "stickers/" + img.ImageID
				stickerInfo := res.Text()

				err = os.WriteFile(stickerPath, data, 0666)
				if err != nil {
					logrus.Warnln("write stickers error:", err)
					continue
				}
				stickers = append(stickers, sticker.Sticker{Path: stickerPath, Info: stickerInfo})
				err = sticker.SaveStickers(stickers)
				if err != nil {
					logrus.Warnln("save stickers error:", err)
					continue
				}
			}
		}

		// 回复逻辑
		if atMe {
			//if atMe || event.Sender.Uin == 3978501172 {
			in, err := formatElements(qqclient, event)
			if err != nil {
				logrus.Warnln("format elements error:", err)
			}
			fmt.Println(in)

			var res *genai.GenerateContentResponse

			if llmChat, ok := llmChats[event.GroupUin]; ok {
				res, err = llmChat.SendMessage(llmCtx, in...)
				if err != nil {
					logrus.Warnln("send message error:", err)
				}
			} else {
				llmChat, err := llmClient.Chats.Create(llmCtx, "gemini-2.5-flash", llmConfig, []*genai.Content{})
				if err != nil {
					logrus.Warnln("create chat error:", err)
				}
				llmChats[event.GroupUin] = llmChat
				res, err = llmChat.SendMessage(llmCtx, in...)
				if err != nil {
					logrus.Warnln("send message error:", err)
				}
			}

			saveHistories(llmChats)

			if len(res.Candidates) > 0 {
				out := res.Candidates[0].Content.Parts[0].Text
				fmt.Println(out)

				modelMsg, err := chat.GetMessageFromOutput(out)
				if err != nil {
					logrus.Warnln("get model message error:", err)
				}
				for _, item := range modelMsg.Items {
					switch item.Type() {
					case chat.Text:
						_, err := client.SendGroupMessage(event.GroupUin, []message.IMessageElement{message.NewText(item.(*chat.TextItem).Text)})
						if err != nil {
							logrus.Warnln("send message error:", err)
						}
						time.Sleep(time.Second)
					case chat.Sticker:
						queryPrompt := `你是一个群聊机器人，在此前你已经与群友们进行了对话，并打算发送一个动画表情。你需要根据描述选择一个动画表情并发送，如果找不到合适的表情，可以选择一个有趣的表情，同时不偏离聊天的氛围。
接下来，我会给你表情库里所有的表情的信息，每个表情都有一个索引和一段介绍。你需要找到介绍与描述最为匹配的表情，并输出索引数字。接下来，我会用“[索引]+介绍”的格式输入表情信息。例如：
（例）给定描述为：一个捧着爱心的可爱表情
输入信息：
[4] 图中的动画角色是一个可爱的Q版人物，她有着棕色的短发，头顶有一小撮翘起的头发（アホ毛），左侧刘海处有交叉的发丝。她的眼睛眯成开心的V字形，脸颊上带着红晕，看起来既害羞又充满爱意。她的右侧头发还编成了一个小辫子，上面有一个蓝色的圆形发饰。她双手捧着一个大大的粉色爱心，身边还飘浮着两颗小粉心。这个表情传达出强烈的爱意、感激和羞涩的喜悦，仿佛在用心传递爱，或表达真挚的感谢。它可以用来表达对朋友、家人或爱人的喜爱和支持，或者在感谢他人时使用，非常适合在表白心意、送出祝福、表达害羞的爱意，或是在获得帮助后表示感激等多种温馨场景中使用。
[5] 图中的动漫角色是一个红发女孩，留着齐刘海，扎着两个小巧的马尾辫，身穿白色校服和红色领结。她紧闭双眼，眉头紧锁，嘴角紧抿并微微露齿，脸颊鼓鼓的，仿佛在努力忍耐着什么不悦，整个身体周围的虚线也暗示着一种轻微的恼火或不稳定的情绪。这个表情清晰地表达出一种被激怒、不满、憋屈或强忍怒火的情绪。它非常适合在感到有点生气但又不想完全爆发时使用，比如听到令人无语的言论、遇到不顺心的事情、或者在想表达“我很不爽，但我在忍”这种感受时使用。
输出：
4
接下来，我将给你表情信息和给定的表情描述，请你选择最匹配的索引输出。

给定描述为：%s
输入信息：
%s`
						inputInfo := ""
						for i, stk := range stickers {
							inputInfo += fmt.Sprintf("[%d] %s\n", i, stk.Info)
						}

						prompt := fmt.Sprintf(queryPrompt, item.(*chat.StickerItem).Description, inputInfo)

						res, err := llmClient.Models.GenerateContent(llmCtx, "gemini-2.5-flash", genai.Text(prompt), nil)
						if err != nil {
							logrus.Warnln("generate content error:", err)
							break
						}
						index, err := strconv.Atoi(res.Text())
						if err != nil {
							logrus.Warnln("parse index error:", err)
							break
						}
						if index < 0 && index > len(stickers)-1 {
							logrus.Warnln("sticker index is out of range")
							break
						}
						img, err := message.NewFileImage(stickers[index].Path)
						if err != nil {
							logrus.Warnln("create stickers error:", err)
							break
						}
						img.SubType = 1
						_, err = client.SendGroupMessage(event.GroupUin, []message.IMessageElement{img})
						if err != nil {
							logrus.Warnln("send message error:", err)
							break
						}
					default:
						break
					}
				}
			}
		}
	})

	qqclient.PrivateMessageEvent.Subscribe(func(client *client.QQClient, event *message.PrivateMessage) {
		if event.Elements[0].Type() == message.Image {
			data, err := chat.GetImageBytesFromURL(event.Elements[0].(*message.ImageElement).URL)
			if err != nil {
				logrus.Warnln("get image bytes error:", err)
			}
			img := message.NewImage(data)
			img.SubType = 1
			_, err = client.SendPrivateMessage(event.Sender.Uin, []message.IMessageElement{img})
			if err != nil {
				logrus.Warnln("send message error:", err)
			}
		}
		//img, err := message.NewFileImage("testprivate.png")
		//img.SubType = 1
		//_, err = client.SendPrivateMessage(event.Sender.Uin, []message.IMessageElement{img})
		//if err != nil {
		//	return
		//}
	})

	qqclient.DisconnectedEvent.Subscribe(func(client *client.QQClient, event *client.DisconnectedEvent) {
		logger.Infof("连接已断开：%v", event.Message)
	})

	err = func(c *client.QQClient, passwordLogin bool) error {
		logger.Info("login with password")
		// 如果登录信息存在，可以使用fastlogin
		err := c.FastLogin()
		if err == nil {
			return nil
		}

		if passwordLogin {
			// 密码登录，目前无法使用
			ret, err := c.PasswordLogin()
			for {
				if err != nil {
					logger.Errorf("密码登录失败: %s", err)
					break
				}
				if ret.Success {
					return nil
				}
				switch ret.Error {
				case client.SliderNeededError:
					logger.Warnln("captcha verification required")
					logger.Warnln(ret.VerifyURL)
					aid := strings.Split(strings.Split(ret.VerifyURL, "sid=")[1], "&")[0]
					logger.Warnln("ticket?->")
					ticket := utils.ReadLine()
					logger.Warnln("rand_str?->")
					randStr := utils.ReadLine()
					ret, err = c.SubmitCaptcha(ticket, randStr, aid)
					continue
				case client.UnsafeDeviceError:
					vf, err := c.GetNewDeviceVerifyURL()
					if err != nil {
						return err
					}
					logger.Infoln(vf)
					err = c.NewDeviceVerify(vf)
					if err != nil {
						return err
					}
				default:
					logger.Errorf("Unhandled exception raised: %s", ret.ErrorMessage)
				}
			}
		}
		logger.Infoln("login with qrcode")

		// 扫码登录流程
		// 首先获取二维码
		png, _, err := c.FetchQRCodeDefault()
		if err != nil {
			return err
		}
		qrcodePath := "qrcode.png"
		// 保存到本地以供扫码
		err = os.WriteFile(qrcodePath, png, 0666)
		if err != nil {
			return err
		}
		logger.Infof("qrcode saved to %s", qrcodePath)
		for {
			// 轮询二维码扫描结果
			retCode, err := c.GetQRCodeResult()
			if err != nil {
				logger.Errorln(err)
				return err
			}
			// 等待扫码
			if retCode.Waitable() {
				time.Sleep(3 * time.Second)
				continue
			}
			if !retCode.Success() {
				return errors.New(retCode.Name())
			}
			break
		}
		// 扫码完成后就可以进行登录
		_, err = c.QRCodeLogin()
		return err
	}(qqclient, false)

	if err != nil {
		logger.Errorln("login err:", err)
		return
	}
	logger.Infoln("login successed")

	defer qqclient.Release()

	defer func() {
		// 序列化登录信息以便下次使用
		data, err = qqclient.Sig().Marshal()
		if err != nil {
			logger.Errorln("marshal sig.bin err:", err)
			return
		}
		err = os.WriteFile("sig.bin", data, 0644)
		if err != nil {
			logger.Errorln("write sig.bin err:", err)
			return
		}
		logger.Infoln("sig saved into sig.bin")
	}()

	// setup the main stop channel
	mc := make(chan os.Signal, 2)
	signal.Notify(mc, os.Interrupt, syscall.SIGTERM)
	for {
		switch <-mc {
		case os.Interrupt, syscall.SIGTERM:
			return
		}
	}
}

// protocolLogger from https://github.com/Mrs4s/go-cqhttp/blob/a5923f179b360331786a6509eb33481e775a7bd1/cmd/gocq/main.go#L501
type protocolLogger struct{}

const fromProtocol = "Lgr -> "

func (p protocolLogger) Info(format string, arg ...any) {
	logger.Infof(fromProtocol+format, arg...)
}

func (p protocolLogger) Warning(format string, arg ...any) {
	logger.Warnf(fromProtocol+format, arg...)
}

func (p protocolLogger) Debug(format string, arg ...any) {
	logger.Debugf(fromProtocol+format, arg...)
}

func (p protocolLogger) Error(format string, arg ...any) {
	logger.Errorf(fromProtocol+format, arg...)
}

func (p protocolLogger) Dump(data []byte, format string, arg ...any) {
	message := fmt.Sprintf(format, arg...)
	if _, err := os.Stat(dumpspath); err != nil {
		err = os.MkdirAll(dumpspath, 0o755)
		if err != nil {
			logger.Errorf("出现错误 %v. 详细信息转储失败", message)
			return
		}
	}
	dumpFile := path.Join(dumpspath, fmt.Sprintf("%v.dump", time.Now().Unix()))
	logger.Errorf("出现错误 %v. 详细信息已转储至文件 %v 请连同日志提交给开发者处理", message, dumpFile)
	_ = os.WriteFile(dumpFile, data, 0o644)
}

const (
	// 定义颜色代码
	colorReset  = "\x1b[0m"
	colorRed    = "\x1b[31m"
	colorYellow = "\x1b[33m"
	colorGreen  = "\x1b[32m"
	colorBlue   = "\x1b[34m"
	colorWhite  = "\x1b[37m"
)

var logger = logrus.New()

func init() {
	logger.SetLevel(logrus.TraceLevel)
	logger.SetFormatter(&ColoredFormatter{})
	logger.SetOutput(colorable.NewColorableStdout())
}

type ColoredFormatter struct{}

func (f *ColoredFormatter) Format(entry *logrus.Entry) ([]byte, error) {
	// 获取当前时间戳
	timestamp := time.Now().Format("2006-01-02 15:04:05")

	// 根据日志级别设置相应的颜色
	var levelColor string
	switch entry.Level {
	case logrus.DebugLevel:
		levelColor = colorBlue
	case logrus.InfoLevel:
		levelColor = colorGreen
	case logrus.WarnLevel:
		levelColor = colorYellow
	case logrus.ErrorLevel, logrus.FatalLevel, logrus.PanicLevel:
		levelColor = colorRed
	default:
		levelColor = colorWhite
	}

	return utils.S2B(fmt.Sprintf("[%s] [%s%s%s]: %s\n",
		timestamp, levelColor, strings.ToUpper(entry.Level.String()), colorReset, entry.Message)), nil
}
