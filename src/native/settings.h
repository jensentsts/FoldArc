#pragma once
#include "appearance.h"
namespace foldarc {
class Settings final : public QDialog {
    QLineEdit *search = new QLineEdit;
    QVBoxLayout *list;
    QWidget *archive = new QWidget;
    QHash<QString, QCheckBox *> checks;
    QJsonArray current;
    QStackedLayout *pages = new QStackedLayout;
    QToolButton *history;
    QComboBox *versions = nullptr;
    void backToSettings() {
        pages->setCurrentIndex(0);
        history->setFocus();
    }
    void reject() override {
        if (pages->currentIndex() > 0)
            backToSettings();
        else
            QDialog::reject();
    }
    void filter() {
        const auto keyword = search->text().trimmed();
        bool show = false;
        for (auto *check : checks) {
            bool match = ("压缩与解压 " + check->text()).contains(keyword, Qt::CaseInsensitive);
            check->setVisible(match);
            show |= match;
        }
        archive->setVisible(show);
        for (int i = 0; i < list->count(); i++) {
            auto *row = list->itemAt(i)->widget();
            row->setVisible(row->property("keywords").toString().contains(keyword, Qt::CaseInsensitive));
        }
    }
    QToolButton *action(QString text, QWidget *parent) {
        auto *b = new QToolButton(parent);
        b->setObjectName("edge");
        b->setText(text);
        b->setFixedHeight(layout::field);
        return b;
    }
    QLabel *title(QString s) {
        auto *l = new QLabel(s);
        l->setObjectName("previewTitle");
        l->setTextFormat(Qt::PlainText);
        return l;
    }

  public:
    std::function<void(QString, QString)> command;
    Settings(QWidget *parent, const QJsonObject &prefs) : QDialog(parent) {
        setWindowTitle("设置");
        setMinimumSize(530, 400);
        resize(680, 580);
        setLayout(pages);
        auto *general = new QWidget;
        pages->addWidget(general);
        auto *v = new QVBoxLayout(general);
        v->setContentsMargins(20, 16, 20, 16);
        v->setSpacing(10);
        search->setPlaceholderText("搜索设置");
        search->setClearButtonEnabled(true);
        auto *top = new QHBoxLayout;
        top->addWidget(new Field(search, false), 1);
        history = action("更新记录", general);
        history->setProperty("accessKey", "releaseNotes");
        connect(history, &QToolButton::clicked, this, [this] {
            if (versions) {
                pages->setCurrentIndex(1);
                versions->setFocus();
            } else {
                history->setEnabled(false);
                command({}, "releaseNotes");
            }
        });
        top->addWidget(history);
        v->addLayout(top);
        connect(search, &QLineEdit::textChanged, this, [this] { filter(); });
        auto *options = new QVBoxLayout(archive);
        options->setContentsMargins(0, 4, 0, 4);
        options->addWidget(title("压缩与解压 · 完成后的操作"));
        for (auto pair :
             {qMakePair("revealPack", "压缩后打开压缩包所在目录"), qMakePair("reveal", "解压后打开输出目录"),
              qMakePair("revealInApp", "使用叠卷查看上述目录")}) {
            auto *check = new QCheckBox(pair.second);
            checks.insert(pair.first, check);
            check->setChecked(prefs.value(pair.first).toBool());
            check->setMinimumHeight(layout::field);
            options->addWidget(check);
            connect(check, &QCheckBox::clicked, this, [this, pair] { command(pair.first, "pref"); });
        }
        v->addWidget(archive);
        auto *head = new QHBoxLayout;
        head->addWidget(title("插件"));
        head->addStretch();
        auto *install = action("添加插件", this);
        install->setIcon(glyph("plus"));
        install->setToolButtonStyle(Qt::ToolButtonTextBesideIcon);
        connect(install, &QToolButton::clicked, this, [this] {
            const auto path =
                QFileDialog::getOpenFileName(this, "添加插件", {}, "FoldArc 插件 (*.faplug *.json)");
            if (!path.isEmpty())
                command(path, "add");
        });
        head->addWidget(install);
        v->addLayout(head);
        auto *scroll = new QScrollArea;
        scroll->setFrameShape(QFrame::NoFrame);
        scroll->setWidgetResizable(true);
        auto *panel = new QWidget;
        scroll->setWidget(panel);
        list = new QVBoxLayout(panel);
        list->setContentsMargins(0, 0, 0, 0);
        list->setAlignment(Qt::AlignTop);
        v->addWidget(scroll, 1);
    }
    void showHistory(const QJsonArray &notes) {
        history->setEnabled(true);
        if (notes.isEmpty() || versions)
            return;
        auto *page = new QWidget;
        auto *layout = new QVBoxLayout(page);
        layout->setContentsMargins(20, 16, 20, 16);
        auto *bar = new QHBoxLayout;
        auto *back = action("返回设置", page);
        connect(back, &QToolButton::clicked, this, &Settings::backToSettings);
        bar->addWidget(back);
        versions = new QComboBox;
        versions->setObjectName("releaseVersions");
        versions->setAccessibleName("更新记录");
        for (auto value : notes)
            versions->addItem(value.toObject()["Release"].toString(), value.toObject()["Version"].toString());
        bar->addWidget(versions, 1);
        layout->addLayout(bar);
        auto *body = new QTextBrowser;
        body->setObjectName("releaseBody");
        body->setFrameShape(QFrame::NoFrame);
        layout->addWidget(body, 1);
        auto select = [body, notes](int index) {
            auto entry = notes.at(index).toObject();
            body->clear();
            QTextCursor cursor(body->document());
            QTextCharFormat heading;
            heading.setFontWeight(QFont::DemiBold);
            cursor.insertText(entry["Summary"].toString());
            for (auto value : entry["Sections"].toArray()) {
                auto section = value.toObject();
                cursor.insertText("\n\n" + section["Topic"].toString() + "\n", heading);
                cursor.insertText(section["Body"].toString(), QTextCharFormat{});
            }
            body->moveCursor(QTextCursor::Start);
        };
        connect(versions, &QComboBox::currentIndexChanged, body, select);
        select(0);
        pages->addWidget(page);
        pages->setCurrentWidget(page);
        versions->setFocus();
    }

    void sync(const QJsonObject &state) {
        for (auto it = checks.begin(); it != checks.end(); ++it)
            it.value()->setChecked(state.value("prefs").toObject().value(it.key()).toBool());
        if (!state.contains("plugins"))
            return;
        auto plugins = state.value("plugins").toArray();
        if (current == plugins)
            return;
        current = plugins;
        while (auto *item = list->takeAt(0)) {
            item->widget()->deleteLater();
            delete item;
        }
        for (auto v : plugins) {
            auto p = v.toObject();
            auto id = p["id"].toString(), name = p["name"].toString(), detail = p["detail"].toString();
            bool enabled = p["enabled"].toBool(), removed = p["removed"].toBool(),
                 external = p["external"].toBool();
            auto *row = new QFrame;
            row->setObjectName("pluginRow");
            row->setProperty("keywords", "插件 " + name + " " + detail);
            auto *h = new QHBoxLayout(row);
            h->setContentsMargins(14, 10, 14, 10);
            auto *labels = new QVBoxLayout;
            labels->addWidget(title(name));
            auto *desc = new QLabel(removed ? "已卸载" : detail);
            desc->setTextFormat(Qt::PlainText);
            desc->setWordWrap(true);
            desc->setObjectName("previewMeta");
            labels->addWidget(desc);
            h->addLayout(labels, 1);
            if (removed) {
                auto *b = action("重新安装", row);
                connect(b, &QToolButton::clicked, this, [this, id] { command(id, "install"); });
                h->addWidget(b);
            } else {
                if (enabled && p["toggle"].toBool()) {
                    auto *preview = new QCheckBox("预览", row);
                    preview->setChecked(!p["muted"].toBool());
                    connect(preview, &QCheckBox::clicked, this,
                            [this, id](bool on) { command(id, on ? "previewOn" : "previewOff"); });
                    h->addWidget(preview);
                }
                auto *control = new QCheckBox("启用", row);
                control->setChecked(enabled);
                connect(control, &QCheckBox::clicked, this,
                        [this, id](bool on) { command(id, on ? "on" : "off"); });
                h->addWidget(control);
                auto *remove = action("卸载", row);
                connect(remove, &QToolButton::clicked, this, [this, id, name, external] {
                    auto prompt = external ? "卸载后需要从文件重新添加。" : "可以在这里重新安装。";
                    if (QMessageBox::question(this, "卸载插件", "卸载「" + name + "」？\n" + prompt,
                                              QMessageBox::Yes | QMessageBox::Cancel,
                                              QMessageBox::Cancel) == QMessageBox::Yes)
                        command(id, "remove");
                });
                h->addWidget(remove);
            }
            list->addWidget(row);
        }
        filter();
    }
};
} // namespace foldarc
