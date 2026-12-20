// FoldArc desktop. The host owns widgets and the OS event loop. Selection,
// history, search, paging, split groups and archive I/O live in the session.
#include <QtWidgets>
#include <cerrno>
#include <cstdio>
#include <unistd.h>

using Frame = QJsonObject;

static QString droppedFolder(const QMimeData *data) {
    const auto urls = data->urls();
    if (urls.size() != 1 || !urls.first().isLocalFile())
        return {};
    const auto path = urls.first().toLocalFile();
    return QFileInfo(path).isDir() ? path : QString();
}

class FolderTabs final : public QTabBar {
  public:
    std::function<void(QString)> openFolder;
    FolderTabs() {
        setAcceptDrops(true);
        setTabsClosable(true);
        setExpanding(false);
        setElideMode(Qt::ElideMiddle);
        setMovable(true);
        setDocumentMode(true);
        setContextMenuPolicy(Qt::CustomContextMenu);
    }
    void dragEnterEvent(QDragEnterEvent *e) override {
        if (e->mimeData()->urls().size() == 1 && e->mimeData()->urls().first().isLocalFile()) {
            e->setDropAction(Qt::CopyAction);
            e->accept();
        }
    }
    void dropEvent(QDropEvent *e) override {
        const auto folder = droppedFolder(e->mimeData());
        if (!folder.isEmpty()) {
            openFolder(folder);
            e->setDropAction(Qt::CopyAction);
            e->accept();
        }
    }
};

class Listing final : public QTreeWidget {
  public:
    std::function<void(Frame, bool)> pick;
    void mousePressEvent(QMouseEvent *e) override {
        auto *item = itemAt(e->pos());
        if (item && e->button() == Qt::LeftButton) {
            QStyleOptionViewItem option;
            initViewItemOption(&option);
            option.rect = visualItemRect(item);
            option.features |= QStyleOptionViewItem::HasCheckIndicator;
            auto box = style()->subElementRect(QStyle::SE_ItemViewItemCheckIndicator, &option, this);
            if (box.adjusted(-3, -3, 3, 3).contains(e->pos())) {
                pick(row(item), true);
                e->accept();
                return;
            }
        }
        QTreeWidget::mousePressEvent(e);
    }
    void keyPressEvent(QKeyEvent *e) override {
        if (e->key() == Qt::Key_Space && currentItem()) {
            pick(row(currentItem()), true);
            return;
        }
        QTreeWidget::keyPressEvent(e);
    }
    Listing() {
        setRootIsDecorated(false);
        setIconSize(QSize(20, 20));
        setStyleSheet("QTreeView::item { padding: 5px 2px; } QHeaderView::section { padding: 6px; }");
        setUniformRowHeights(true);
        setSelectionMode(ExtendedSelection);
        setHeaderLabels({"名称", "类型", "大小", "修改时间"});
        header()->setSectionResizeMode(0, QHeaderView::Stretch);
        header()->setSectionsClickable(true);
        setColumnWidth(3, 150);
        setDragEnabled(true);
        setContextMenuPolicy(Qt::CustomContextMenu);
    }
    Frame row(QTreeWidgetItem *item) const {
        return item ? item->data(0, Qt::UserRole).toJsonObject() : Frame();
    }
    static int id(Frame r) { return r.value("ID").toInt(r.value("id").toInt()); }
    static QString name(Frame r) { return r.value("name").toString(r.value("Name").toString()); }
    static QString path(Frame r) { return r.value("path").toString(r.value("Path").toString()); }
    static bool folder(Frame r) { return r["Dir"].toBool() || r["icon"] == "folder" || r["icon"] == "drive"; }
    void startDrag(Qt::DropActions) override {
        QList<QUrl> paths;
        for (auto *item : selectedItems()) {
            const auto p = path(row(item));
            if (QDir::isAbsolutePath(p))
                paths.append(QUrl::fromLocalFile(p));
        }
        if (paths.isEmpty())
            return;
        QDrag drag(this);
        auto *data = new QMimeData;
        data->setUrls(paths);
        drag.setMimeData(data);
        if (currentItem())
            drag.setPixmap(currentItem()->icon(0).pixmap(32, 32));
        drag.exec(Qt::CopyAction);
    }
    void populate(QJsonArray rows, QString key) {
        QSignalBlocker guard(this);
        const bool reuse = property("location").toString() == key && topLevelItemCount() == rows.size();
        int offset = verticalScrollBar()->value();
        bool sameWindow = property("location").toString() == key;
        auto focus = row(currentItem());
        setUpdatesEnabled(false);
        if (!reuse)
            clear();
        QTreeWidgetItem *first = nullptr;
        int i = 0;
        for (auto it : rows) {
            auto r = it.toObject();
            auto *line = reuse ? topLevelItem(i) : new QTreeWidgetItem(this);
            ++i;
            const QStringList values{name(r), r["type"].toString(r["Type"].toString()),
                                     r["size"].toString(r["Size"].toString()),
                                     r["date"].toString(r["Date"].toString())};
            for (int col = 0; col < values.size(); ++col)
                line->setText(col, values[col]);
            line->setFlags(line->flags() & ~Qt::ItemIsUserCheckable);
            line->setData(0, Qt::UserRole, r);
            line->setIcon(0, style()->standardIcon(r["icon"] == "drive" ? QStyle::SP_DriveHDIcon
                                                   : folder(r)          ? QStyle::SP_DirIcon
                                                                        : QStyle::SP_FileIcon));
            line->setTextAlignment(2, Qt::AlignRight | Qt::AlignVCenter);
            bool selected = r["selected"].toBool() || r["Selected"].toBool() || r["Picked"].toBool();
            line->setCheckState(0, selected ? Qt::Checked : Qt::Unchecked);
            line->setSelected(selected);
            if (selected && !first)
                first = line;
            if (sameWindow && !focus.isEmpty() && id(focus) == id(r))
                setCurrentItem(line, 0, QItemSelectionModel::NoUpdate);
        }
        setUpdatesEnabled(true);
        setProperty("location", key);
        if (sameWindow)
            verticalScrollBar()->setValue(offset);
        else if (first) {
            setCurrentItem(first, 0, QItemSelectionModel::NoUpdate);
            scrollToItem(first, PositionAtCenter);
        }
    }
};

class Desktop final : public QMainWindow {
    QSocketNotifier input{STDIN_FILENO, QSocketNotifier::Read};
    QByteArray buffer;
    Frame view, panes;
    bool awaiting = false;
    QQueue<Frame> queue;
    FolderTabs *tabs = new FolderTabs;
    Listing *mainList = new Listing, *peer = new Listing;
    QSplitter *split = new QSplitter;
    QLineEdit *path = new QLineEdit, *search = new QLineEdit;
    QStackedWidget *pages = new QStackedWidget;
    QTextBrowser *preview = new QTextBrowser;
    QDockWidget *inspector = new QDockWidget("预览", this);
    QToolBar *commands = addToolBar("操作"), *navigation = addToolBar("位置");
    QTimer poll, resizeDelay;
    QLabel *page = new QLabel;
    QProgressBar *progress = new QProgressBar;
    QAction *save, *test, *extract, *compress, *add, *newTab, *divide, *previous, *next;
    int active = 0;
    void pump() {
        if (awaiting || queue.isEmpty())
            return;
        auto line = QJsonDocument(queue.dequeue()).toJson(QJsonDocument::Compact) + '\n';
        awaiting = true;
        if (fwrite(line.constData(), 1, line.size(), stdout) != size_t(line.size()) || fflush(stdout) != 0)
            qApp->exit(1);
    }
    void send(QString op, int id = 0, QString value = {}, QString password = {}, bool toggle = false) {
        auto keys = QApplication::keyboardModifiers();
        Frame data{{"op", op},
                   {"id", id},
                   {"value", value},
                   {"password", password},
                   {"multi", toggle || keys.testFlag(Qt::ControlModifier)},
                   {"range", !toggle && keys.testFlag(Qt::ShiftModifier)}};
        if (!queue.isEmpty() && queue.back()["op"] == op && (op == "paneResize" || op == "search"))
            queue.back() = data;
        else
            queue.enqueue(data);
        pump();
    }
    void receive() {
        char bytes[32768];
        auto n = ::read(STDIN_FILENO, bytes, sizeof(bytes));
        if (n < 0 && errno == EINTR)
            return;
        if (n <= 0) {
            qApp->exit(1);
            return;
        }
        buffer.append(bytes, int(n));
        if (!buffer.endsWith('\n'))
            return;
        auto doc = QJsonDocument::fromJson(buffer);
        buffer.clear();
        if (!doc.isObject()) {
            qApp->exit(1);
            return;
        }
        view = doc.object();
        apply();
        awaiting = false;
        pump();
    }
    void open() {
        auto file = QFileDialog::getOpenFileName(this, "打开压缩包");
        if (!file.isEmpty())
            send("open", 0, file);
    }
    void settings() {
        QDialog dialog(this);
        dialog.setWindowTitle("设置");
        QVBoxLayout layout(&dialog);
        QGroupBox group("压缩与解压 · 完成后的操作");
        QVBoxLayout options(&group);
        for (auto pair :
             {qMakePair("revealPack", "压缩后打开压缩包所在目录"), qMakePair("reveal", "解压后打开输出目录"),
              qMakePair("revealInApp", "使用叠卷查看上述目录")}) {
            auto *box = new QCheckBox(pair.second);
            box->setChecked(view["prefs"].toObject()[pair.first].toBool());
            options.addWidget(box);
            connect(box, &QCheckBox::toggled, this, [this, pair] { send("pref", 0, pair.first); });
        }
        layout.addWidget(&group);
        dialog.exec();
    }
    void createActions() {
        auto action = [this](QToolBar *bar, QString name, auto callback, QKeySequence key = {}) {
            auto *a = bar->addAction(name);
            connect(a, &QAction::triggered, this, callback);
            if (!key.isEmpty())
                a->setShortcut(key);
            return a;
        };
        action(commands, "首页", [this] { send("home"); });
        action(commands, "文件管理器", [this] { send("manager"); });
        action(commands, "打开", [this] { open(); }, QKeySequence::Open);
        action(commands, "新建压缩包", [this] { send("new"); }, QKeySequence::New);
        add = action(commands, "添加", [this] {
            auto p = QFileDialog::getOpenFileName(this, "添加文件");
            if (!p.isEmpty())
                send("add", 0, p);
        });
        compress = action(commands, "压缩所选", [this] { send("compress"); });
        save = action(
            commands, "保存",
            [this] {
                auto p = QFileDialog::getSaveFileName(this, "保存压缩包", "Archive.zip");
                if (!p.isEmpty())
                    send("save", 0, p);
            },
            QKeySequence::Save);
        test = action(commands, "测试", [this] { send("test"); });
        extract = action(commands, "解压到", [this] {
            auto p = QFileDialog::getExistingDirectory(this, "解压到");
            if (!p.isEmpty())
                send("extract", 0, p);
        });
        action(commands, "设置", [this] { settings(); }, QKeySequence::Preferences);
        action(navigation, "←", [this] { send("back"); }, QKeySequence::Back);
        action(navigation, "→", [this] { send("forward"); }, QKeySequence::Forward);
        action(navigation, "↑", [this] { send("up"); }, QKeySequence("Alt+Up"));
        action(navigation, "刷新", [this] { send("refresh"); }, QKeySequence::Refresh);
        navigation->addWidget(path);
        path->setMinimumWidth(180);
        path->addAction(style()->standardIcon(QStyle::SP_ArrowForward), QLineEdit::TrailingPosition);
        connect(path->actions().last(), &QAction::triggered, this,
                [this] { send("address", 0, path->text()); });
        connect(path, &QLineEdit::returnPressed, this, [this] { send("address", 0, path->text()); });
        divide = action(navigation, "分栏", [this] { send("paneSplit"); });
        search->setPlaceholderText("搜索");
        search->setClearButtonEnabled(true);
        search->setMaximumWidth(300);
        navigation->addWidget(search);
        connect(search, &QLineEdit::textEdited, this, [this](const QString &s) { send("search", 0, s); });
        connect(search, &QLineEdit::returnPressed, this, [this] { send("search", 0, search->text()); });
        auto *find = new QShortcut(QKeySequence::Find, this);
        connect(find, &QShortcut::activated, this, [this] {
            search->setFocus();
            search->selectAll();
        });
        newTab = action(navigation, "＋", [this] { send("paneNew"); }, QKeySequence::AddTab);
        previous = action(navigation, "‹", [this] { send("page", view["page"].toInt() - 1); });
        navigation->addWidget(page);
        next = action(navigation, "›", [this] { send("page", view["page"].toInt() + 1); });
    }
    void tabMenu(QPoint point) {
        int i = tabs->tabAt(point);
        if (i < 0)
            return;
        auto tab = tabs->tabData(i).toJsonObject();
        auto path = tab["Path"].toString();
        QMenu menu;
        menu.addAction("新建标签页", this, [this] { send("paneNew"); });
        menu.addAction("复制标签页", this,
                       [this, path] { send(path.isEmpty() ? "paneRoot" : "paneFolder", 0, path); });
        if (!path.isEmpty())
            menu.addAction("复制路径", this, [path] { QApplication::clipboard()->setText(path); });
        menu.addSeparator();
        menu.addAction("关闭标签页", this, [this, tab] { send("paneClose", tab["ID"].toInt()); })
            ->setEnabled(tabs->count() > 1);
        menu.exec(tabs->mapToGlobal(point));
    }
    // The native clipboard, rename dialog and recoverable trash are host services.
    // Only filesystem rows can use them. Never treat an archive member as a local path.
    void fileActions(QMenu &menu, const QStringList &paths) {
        if (paths.isEmpty())
            return;
        auto *actions = new QWidgetAction(&menu);
        auto *bar = new QWidget;
        auto *layout = new QHBoxLayout(bar);
        layout->setContentsMargins(4, 2, 4, 2);
        layout->setSpacing(2);
        auto addAction = [&](QString icon, QString label, auto fn) {
            auto *button = new QToolButton(bar);
            button->setAutoRaise(true);
            button->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Preferred);
            button->setMinimumSize(42, 34);
            button->setAccessibleName(label);
            button->setToolTip(label);
            button->setIcon(QIcon::fromTheme(icon));
            if (button->icon().isNull())
                button->setText(label);
            connect(button, &QToolButton::clicked, this, [&menu, fn] {
                menu.close();
                fn();
            });
            layout->addWidget(button);
        };
        auto clipboard = [paths](bool cut) {
            auto *mime = new QMimeData;
            QList<QUrl> urls;
            QByteArray files = cut ? "cut" : "copy";
            for (const auto &path : paths) {
                auto url = QUrl::fromLocalFile(path);
                urls.append(url);
                files += '\n' + url.toEncoded();
            }
            mime->setUrls(urls);
            mime->setData("x-special/gnome-copied-files", files);
            mime->setData("application/x-kde-cutselection", cut ? "1" : "0");
            QApplication::clipboard()->setMimeData(mime);
        };
#ifndef Q_OS_MACOS
        addAction("edit-cut", "剪切", [clipboard] { clipboard(true); });
#endif
        addAction("edit-copy", "复制", [clipboard] { clipboard(false); });
        if (paths.size() == 1)
            addAction("edit-rename", "重命名", [this, p = paths.first()] {
                const QFileInfo info(p);
                bool ok = false;
                const auto name =
                    QInputDialog::getText(this, "重命名", "名称", QLineEdit::Normal, info.fileName(), &ok);
                if (!ok || name == info.fileName())
                    return;
                if (name.isEmpty() || name == "." || name == ".." || name.contains('/') ||
                    !info.dir().rename(info.fileName(), name)) {
                    QMessageBox::warning(this, "重命名", "名称无效、目标已存在或无法修改");
                    return;
                }
                send("refresh");
            });
        addAction("user-trash", "移入回收站", [this, paths] {
            if (QMessageBox::question(this, "移入回收站", QString("将 %1 项移入回收站？").arg(paths.size()),
                                      QMessageBox::Yes | QMessageBox::Cancel,
                                      QMessageBox::Cancel) != QMessageBox::Yes)
                return;
            for (const auto &path : paths) {
                QFile file(path);
                if (!file.moveToTrash()) {
                    QMessageBox::warning(this, "移入回收站", file.errorString());
                    break;
                }
            }
            send("refresh");
        });
        actions->setDefaultWidget(bar);
        auto *first = menu.actions().value(0, nullptr);
        menu.insertAction(first, actions);
        menu.insertSeparator(first);
    }
    void listMenu(QPoint point) {
        auto r = mainList->row(mainList->itemAt(point));
        if (r.isEmpty())
            return;
        QMenu menu;
        auto p = Listing::path(r);
        if (view["localFolder"].toBool() && QDir::isAbsolutePath(p)) {
            QStringList paths;
            for (const auto &row : view["rows"].toArray()) {
                auto obj = row.toObject();
                if (obj["selected"].toBool())
                    paths << Listing::path(obj);
            }
            if (!paths.contains(p)) {
                paths = {p};
                send("select", Listing::id(r));
            }
            if (paths.size() == 1) {
                menu.addAction(view["revealLabel"].toString("在文件管理器中显示"), this,
                               [this, r, p] { send("revealItems", Listing::id(r), p); });
            }
            if (paths.size() == 1 || paths.size() == view["selected"].toInt())
                fileActions(menu, paths);
        }
        menu.addAction("打开", this, [this, r] { enter(r); });
        if (!p.isEmpty()) {
            if (Listing::folder(r))
                menu.addAction("在新标签页中打开", this, [this, p] { send("paneFolder", 0, p); });
            menu.addAction("复制路径", this, [p] { QApplication::clipboard()->setText(p); });
        }
        menu.addAction("复制文件名", this, [r] { QApplication::clipboard()->setText(Listing::name(r)); });
        menu.exec(mainList->viewport()->mapToGlobal(point));
    }
    void enter(Frame row) {
        if (view["locationGrid"].toBool())
            send("address", 0, Listing::path(row));
        else
            send("enter", Listing::id(row));
    }
    void populateTabs() {
        QSignalBlocker guard(tabs);
        auto items = panes["Items"].toArray();
        while (tabs->count() > items.size())
            tabs->removeTab(tabs->count() - 1);
        for (int i = 0; i < items.size(); ++i) {
            auto t = items.at(i).toObject();
            if (i >= tabs->count())
                tabs->addTab("");
            tabs->setTabText(i, t["Title"].toString());
            tabs->setTabIcon(i, style()->standardIcon(t["Path"].toString().isEmpty() ? QStyle::SP_ComputerIcon
                                                                                     : QStyle::SP_DirIcon));
            tabs->setTabData(i, t);
            tabs->setTabToolTip(i, t["Path"].toString());
            if (t["Active"].toBool()) {
                tabs->setCurrentIndex(i);
                active = t["ID"].toInt();
            }
        }
        bool visible = panes["Open"].toBool();
        tabs->setVisible(visible);
        divide->setVisible(visible);
        newTab->setVisible(visible);
        newTab->setEnabled(items.size() < 8);
        divide->setText(panes["Split"].toBool() ? "解除分栏" : "分栏");
    }
    void apply() {
        panes = view["panes"].toObject();
        populateTabs();
        bool home = view["home"].toBool(), busy = view["busy"].toBool(), dual = panes["Split"].toBool();
        pages->setCurrentIndex(home ? 0 : 1);
        setWindowTitle(view["title"].toString() + "  ·  FoldArc");
        statusBar()->setVisible(!home);
        navigation->setVisible(!home);
        inspector->setVisible(!home);
        statusBar()->showMessage(view["summary"].toString() + "   " + view["status"].toString());
        progress->setVisible(busy);
        if (!search->hasFocus())
            search->setText(view["query"].toString());
        if (!path->hasFocus())
            path->setText(view["address"].toString());
        auto number = view["page"].toInt(), count = qMax(1, view["pages"].toInt());
        previous->setVisible(count > 1);
        previous->setEnabled(number > 0);
        next->setVisible(count > 1);
        next->setEnabled(number + 1 < count);
        page->setVisible(count > 1);
        page->setText(QString("%1 / %2").arg(number + 1).arg(count));
        QString key = QString::number(active) + "|" + view["address"].toString() + "|" +
                      QString::number(number) + "|" + view["query"].toString();
        mainList->populate(view["rows"].toArray(), key);
        peer->setVisible(dual);
        if (dual) {
            split->setOrientation(panes["Stacked"].toBool() ? Qt::Vertical : Qt::Horizontal);
            int index = panes["PeerLeft"].toBool() ? 0 : 1;
            if (split->indexOf(peer) != index)
                split->insertWidget(index, peer);
            peer->populate(panes["PeerRows"].toArray(), panes["PeerTitle"].toString());
            int ratio = panes["Ratio"].toInt(500);
            if (!resizeDelay.isActive())
                split->setSizes({ratio, 1000 - ratio});
        }
        auto archive = view["archive"].toBool(), draft = view["draft"].toBool();
        save->setEnabled(archive || draft);
        add->setEnabled(draft || (archive && !view["locked"].toBool(true)));
        extract->setEnabled(archive && !draft);
        test->setEnabled(archive && !draft);
        compress->setEnabled((view["localFolder"].toBool() && view["selected"].toInt() > 0) ||
                             (dual && (panes["PeerView"].toObject()["selected"].toInt() > 0 ||
                                       panes["PeerView"].toObject()["Selected"].toInt() > 0)));
        QString text = view["previewTitle"].toString() + "\n" + view["previewInfo"].toString() + "\n\n" +
                       view["text"].toString();
        preview->setPlainText(text.trimmed());
        auto bytes = QByteArray::fromBase64(view["image"].toString().toLatin1());
        if (!bytes.isEmpty()) {
            QImage img = QImage::fromData(bytes);
            if (!img.isNull())
                preview->textCursor().insertImage(img.scaled(qMax(96, preview->width() - 28), 700,
                                                             Qt::KeepAspectRatio, Qt::SmoothTransformation));
        }
        if (busy)
            poll.start(70);
        else if (view["dialog"].isObject()) {
            auto d = view["dialog"].toObject();
            QString title = d["Title"].toString(),
                    detail = d["Detail"].toString() + "\n" + d["Note"].toString();
            if (d["Input"].toBool() || d["Secret"].toBool()) {
                bool ok;
                QString result = QInputDialog::getText(
                    this, title, detail, d["Secret"].toBool() ? QLineEdit::Password : QLineEdit::Normal,
                    d["Name"].toString(), &ok);
                send("answer", ok ? 1 : 0, result);
            } else {
                QMessageBox box(QMessageBox::Question, title, detail, QMessageBox::Cancel, this);
                QList<QAbstractButton *> answers;
                for (auto key : {"Primary", "Secondary", "Other"}) {
                    auto label = d[key].toString();
                    answers.append(label.isEmpty() ? nullptr : box.addButton(label, QMessageBox::ActionRole));
                }
                box.exec();
                send("answer", box.clickedButton() ? answers.indexOf(box.clickedButton()) + 1 : 0);
            }
        } else if (!view["error"].toString().isEmpty()) {
            statusBar()->showMessage(view["error"].toString());
            if (home)
                QMessageBox::warning(this, "FoldArc", view["error"].toString());
        }
    }
    void closeEvent(QCloseEvent *e) override {
        if (view["busy"].toBool() || awaiting) {
            e->ignore();
            return;
        }
        if (view["hasDirty"].toBool() && QMessageBox::question(this, "FoldArc", "放弃未保存的修改？",
                                                               QMessageBox::Yes | QMessageBox::Cancel,
                                                               QMessageBox::Cancel) != QMessageBox::Yes)
            e->ignore();
    }
    void dragEnterEvent(QDragEnterEvent *e) override {
        if (e->mimeData()->hasUrls()) {
            e->setDropAction(Qt::CopyAction);
            e->accept();
        }
    }
    void dropEvent(QDropEvent *e) override {
        auto urls = e->mimeData()->urls();
        if (urls.size() != 1 || !urls.first().isLocalFile())
            return;
        auto p = urls.first().toLocalFile();
        send(view["draft"].toBool() ? "add" : "open", 0, p);
        e->setDropAction(Qt::CopyAction);
        e->accept();
    }

  public:
    Desktop() {
        setAcceptDrops(true);
        commands->setStyleSheet("QToolButton { padding: 7px 9px; }");
        navigation->setStyleSheet(
            "QLineEdit { min-height: 30px; padding: 0 6px; } QToolButton { padding: 5px; }");
        tabs->setStyleSheet("QTabBar::tab { min-height: 29px; padding: 2px 10px; }");
        commands->setMovable(false);
        navigation->setMovable(false);
        insertToolBarBreak(navigation);
        createActions();
        auto *body = new QWidget;
        auto *layout = new QVBoxLayout(body);
        layout->setContentsMargins(0, 0, 0, 0);
        layout->setSpacing(0);
        setCentralWidget(body);
        layout->addWidget(tabs);
        layout->addWidget(pages);
        auto *home = new QWidget;
        auto *grid = new QGridLayout(home);
        grid->setContentsMargins(36, 36, 36, 36);
        grid->setSpacing(16);
        auto card = [this, grid](QString text, QStyle::StandardPixmap icon, int row, int column, int span,
                                 auto fn) {
            auto *button = new QPushButton(style()->standardIcon(icon), text);
            button->setIconSize(QSize(36, 36));
            button->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Expanding);
            grid->addWidget(button, row, column, 1, span);
            connect(button, &QPushButton::clicked, this, fn);
        };
        card("打开文件或拖放到这里", QStyle::SP_DialogOpenButton, 0, 0, 2, [this] { open(); });
        card("新建压缩包", QStyle::SP_FileDialogNewFolder, 1, 0, 1, [this] { send("new"); });
        card("文件管理器", QStyle::SP_ComputerIcon, 1, 1, 1, [this] { send("manager"); });
        pages->addWidget(home);
        pages->addWidget(split);
        split->addWidget(mainList);
        split->addWidget(peer);
        split->setChildrenCollapsible(false);
        inspector->setWidget(preview);
        inspector->setFeatures(QDockWidget::NoDockWidgetFeatures);
        addDockWidget(Qt::RightDockWidgetArea, inspector);
        progress->setRange(0, 0);
        progress->setMaximumHeight(5);
        progress->hide();
        statusBar()->addPermanentWidget(progress);
        poll.setSingleShot(true);
        resizeDelay.setSingleShot(true);
        connect(&poll, &QTimer::timeout, this, [this] { send("state"); });
        connect(split, &QSplitter::splitterMoved, this, [this] { resizeDelay.start(120); });
        connect(&resizeDelay, &QTimer::timeout, this, [this] {
            auto sizes = split->sizes();
            if (sizes.size() == 2 && panes["Split"].toBool())
                send("paneResize", panes["PeerID"].toInt(),
                     QString::number(1000 * sizes[0] / qMax(1, sizes[0] + sizes[1])));
        });
        tabs->openFolder = [this](QString folder) { send("paneFolder", 0, folder); };
        connect(tabs, &QTabBar::customContextMenuRequested, this, &Desktop::tabMenu);
        connect(tabs, &QTabBar::currentChanged, this, [this](int i) {
            if (i >= 0)
                send("paneSelect", tabs->tabData(i).toJsonObject()["ID"].toInt());
        });
        connect(tabs, &QTabBar::tabCloseRequested, this,
                [this](int i) { send("paneClose", tabs->tabData(i).toJsonObject()["ID"].toInt()); });
        connect(tabs, &QTabBar::tabMoved, this, [this](int from, int to) {
            send("paneMove", tabs->tabData(to).toJsonObject()["ID"].toInt(),
                 QString::number(to + (from < to)));
        });
        connect(mainList, &QWidget::customContextMenuRequested, this, &Desktop::listMenu);
        for (auto *list : {mainList, peer}) {
            list->pick = [this, list](Frame row, bool toggle) {
                send(list == peer ? "panePick" : "select", Listing::id(row), {}, {}, toggle);
            };
            connect(list, &QTreeWidget::itemClicked, this,
                    [list](auto *item, int) { list->pick(list->row(item), false); });
        }
        connect(mainList, &QTreeWidget::itemActivated, this,
                [this](auto *item, int) { enter(mainList->row(item)); });

        connect(mainList->header(), &QHeaderView::sectionClicked, this,
                [this](int i) { send("sort", 0, QStringList{"name", "type", "size", "modified"}.at(i)); });
        connect(&input, &QSocketNotifier::activated, this, [this] { receive(); });
        resize(1160, 720);
        send("state");
    }
};

int main(int argc, char **argv) {
    QApplication app(argc, argv);
    app.setApplicationName("FoldArc");
    Desktop window;
    window.show();
#ifdef FOLDARC_UI_TEST
    QTimer::singleShot(1200, &window, [&] {
        window.grab().save("desktop.png");
        for (auto *list : window.findChildren<QTreeWidget *>()) {
            if (list->isVisible() && list->topLevelItemCount() > 0) {
                auto *first = list->topLevelItem(0);
                list->setCurrentItem(first);
                QKeyEvent space(QEvent::KeyPress, Qt::Key_Space, Qt::NoModifier);
                QApplication::sendEvent(list, &space);
                QTimer::singleShot(350, &window, [&, list] {
                    if (list->topLevelItem(0)->checkState(0) != Qt::Checked) {
                        app.exit(4);
                        return;
                    }
                    QKeyEvent space(QEvent::KeyPress, Qt::Key_Space, Qt::NoModifier);
                    QApplication::sendEvent(list, &space);
                    QTimer::singleShot(350, &window, [&, list] {
                        app.exit(list->topLevelItem(0)->checkState(0) == Qt::Unchecked ? 0 : 5);
                    });
                });
                return;
            }
        }
        app.exit(3);
    });
#endif
    return app.exec();
}
